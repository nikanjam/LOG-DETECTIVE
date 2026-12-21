package buffer

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
	"golang.org/x/sys/unix"
)

var (
	ErrFull     = errors.New("buffer is full")
	ErrDiskLow  = errors.New("free disk is below minimum")
	ErrCorrupt  = errors.New("segment is corrupt")
	ErrGap      = errors.New("undelivered sequence gap")
	crcTable    = crc32.MakeTable(crc32.Castagnoli)
	headerMagic = [8]byte{'L', 'D', 'S', 'E', 'G', '1', '\n', '\n'}
	recordMagic = uint32(0x4C445231)
	maxPayload  = uint32(16 << 20)
)

const headerSize = 32

type Options struct {
	Dir              string
	MaxSizeBytes     int64
	WarnSizeBytes    int64
	MinFreeDiskBytes uint64
	SegmentMaxBytes  int64
	DeliveredGrace   time.Duration
}

type Buffer struct {
	opts       Options
	store      *state.Store
	mu         sync.Mutex
	file       *os.File
	segID      int64
	segPath    string
	minSeq     uint64
	maxSeq     uint64
	bytes      int64
	nextSeq    uint64
	durable    uint64
	dirty      bool
	corrupt    bool
	corruptErr error
	indexes    map[string]map[uint64]int64
}

type Stats struct {
	SizeBytes    int64
	DurableSeq   uint64
	DeliveredSeq uint64
	Undelivered  uint64
	OldestAge    time.Duration
	Corrupt      bool
	Warn         bool
	Full         bool
	Detail       string
}

func Open(store *state.Store, opts Options) (*Buffer, error) {
	if err := os.MkdirAll(opts.Dir, 0o750); err != nil {
		return nil, err
	}
	b := &Buffer{opts: opts, store: store, nextSeq: 1, indexes: map[string]map[uint64]int64{}}
	if err := b.recover(); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *Buffer) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.syncLocked(); err != nil {
		return err
	}
	if b.file != nil {
		if err := b.sealLocked(); err != nil {
			return err
		}
	}
	return nil
}

func (b *Buffer) Corrupt() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.corrupt
}

func (b *Buffer) Append(events []protocol.Event) ([]protocol.Event, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.corrupt {
		return nil, b.corruptError()
	}
	if len(events) == 0 {
		return nil, nil
	}
	if err := b.ensureCapacityLocked(estimate(events)); err != nil {
		return nil, err
	}
	if b.file == nil {
		if err := b.openNewLocked(); err != nil {
			return nil, err
		}
	}
	out := make([]protocol.Event, len(events))
	for i, ev := range events {
		if b.bytes >= b.opts.SegmentMaxBytes && b.maxSeq > 0 {
			if err := b.syncLocked(); err != nil {
				return nil, err
			}
			if err := b.sealLocked(); err != nil {
				return nil, err
			}
			if err := b.openNewLocked(); err != nil {
				return nil, err
			}
		}
		ev.Sequence = b.nextSeq
		payload, err := json.Marshal(ev)
		if err != nil {
			return nil, err
		}
		if uint32(len(payload)) > maxPayload {
			return nil, fmt.Errorf("record exceeds maximum payload")
		}
		if err := writeRecord(b.file, payload); err != nil {
			return nil, err
		}
		if b.minSeq == 0 {
			b.minSeq = ev.Sequence
		}
		b.maxSeq = ev.Sequence
		b.nextSeq++
		b.bytes += int64(12 + len(payload))
		b.dirty = true
		out[i] = ev
	}
	if err := b.persistCatalogLocked("open"); err != nil {
		return nil, err
	}
	return out, nil
}

// Sync fsyncs the open segment. Checkpoints must be saved only after Sync succeeds.
func (b *Buffer) Sync() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.syncLocked()
}

func (b *Buffer) DurableSeq() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.durable
}

func (b *Buffer) ReadRange(from, to uint64) ([]protocol.Event, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if from == 0 || to < from {
		return nil, fmt.Errorf("invalid sequence range %d-%d", from, to)
	}
	if b.corrupt {
		return nil, b.corruptError()
	}
	return b.readRangeLocked(from, to)
}

func (b *Buffer) MarkDelivered(through uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.corrupt {
		return b.corruptError()
	}
	current, err := b.store.DeliveredThrough()
	if err != nil {
		return err
	}
	if through < current {
		return nil
	}
	if through > b.durable {
		return fmt.Errorf("cannot mark undelivered sequence %d beyond durable %d", through, b.durable)
	}
	if through > current {
		if _, err := b.readRangeLocked(current+1, through); err != nil {
			return err
		}
	}
	if err := b.store.SetDeliveredThrough(through); err != nil {
		return err
	}
	return b.cleanupLocked()
}

func (b *Buffer) Stats() (Stats, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delivered, err := b.store.DeliveredThrough()
	if err != nil {
		return Stats{}, err
	}
	size, err := b.sizeLocked()
	if err != nil {
		return Stats{}, err
	}
	var oldest time.Duration
	detail := ""
	if b.corruptErr != nil {
		detail = b.corruptErr.Error()
	}
	if !b.corrupt && b.durable > delivered {
		events, err := b.readRangeLocked(delivered+1, delivered+1)
		if err == nil && len(events) == 1 && !events[0].ObservedAt.IsZero() {
			oldest = time.Since(events[0].ObservedAt)
		}
	}
	undelivered := uint64(0)
	if b.durable > delivered {
		undelivered = b.durable - delivered
	}
	return Stats{
		SizeBytes:    size,
		DurableSeq:   b.durable,
		DeliveredSeq: delivered,
		Undelivered:  undelivered,
		OldestAge:    oldest,
		Corrupt:      b.corrupt,
		Warn:         size >= b.opts.WarnSizeBytes,
		Full:         size >= b.opts.MaxSizeBytes,
		Detail:       detail,
	}, nil
}

func (b *Buffer) recover() error {
	delivered, err := b.store.DeliveredThrough()
	if err != nil {
		return err
	}
	segs, err := b.store.ListSegments()
	if err != nil {
		return err
	}
	known := map[string]state.Segment{}
	catalogByID := map[int64]state.Segment{}
	for _, seg := range segs {
		known[seg.Path] = seg
		catalogByID[seg.ID] = seg
	}
	entries, err := os.ReadDir(b.opts.Dir)
	if err != nil {
		return err
	}
	seen := map[int64]bool{}
	var maxSeq uint64
	var maxID int64
	var scanned []state.Segment
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(b.opts.Dir, entry.Name())
		id, ok := parseSegmentID(entry.Name())
		if !ok {
			continue
		}
		seen[id] = true
		if id > maxID {
			maxID = id
		}
		minSeq, lastSeq, size, scanErr := scanAndRepair(path)
		if scanErr != nil {
			b.markCorrupt(fmt.Errorf("%w: %s: %v", ErrCorrupt, path, scanErr))
			_ = b.store.UpsertSegment(state.Segment{ID: id, Path: path, MinSeq: minSeq, MaxSeq: lastSeq, State: "corrupt", Bytes: size})
			continue
		}
		stateName := "sealed"
		if seg, ok := known[path]; ok && seg.State == "delivered" {
			stateName = "delivered"
		}
		if lastSeq > maxSeq {
			maxSeq = lastSeq
		}
		seg := state.Segment{ID: id, Path: path, MinSeq: minSeq, MaxSeq: lastSeq, Bytes: size, State: stateName}
		if err := b.store.UpsertSegment(seg); err != nil {
			return err
		}
		scanned = append(scanned, seg)
	}
	for _, seg := range segs {
		if seen[seg.ID] {
			continue
		}
		if seg.MaxSeq > delivered {
			b.markCorrupt(fmt.Errorf("%w: catalog segment %d is missing from disk", ErrCorrupt, seg.ID))
			seg.State = "corrupt"
			_ = b.store.UpsertSegment(seg)
		}
	}
	if err := b.verifyContinuity(scanned, delivered); err != nil {
		b.markCorrupt(err)
	}
	b.nextSeq = maxSeq + 1
	if b.nextSeq == 0 {
		b.nextSeq = 1
	}
	b.durable = maxSeq
	b.segID = maxID
	return nil
}

func (b *Buffer) verifyContinuity(segs []state.Segment, delivered uint64) error {
	sort.Slice(segs, func(i, j int) bool { return segs[i].ID < segs[j].ID })
	var prevMax uint64
	var expectID int64
	for i, seg := range segs {
		if i > 0 && seg.ID != expectID+1 && seg.MaxSeq > delivered {
			return fmt.Errorf("%w: unexpected segment gap between %d and %d", ErrGap, expectID, seg.ID)
		}
		expectID = seg.ID
		if seg.MaxSeq == 0 {
			continue
		}
		if seg.MinSeq == 0 || seg.MaxSeq < seg.MinSeq {
			return fmt.Errorf("%w: invalid sequence range in segment %d", ErrCorrupt, seg.ID)
		}
		if prevMax > 0 && seg.MinSeq <= prevMax {
			return fmt.Errorf("%w: sequence reuse at %d", ErrCorrupt, seg.MinSeq)
		}
		if prevMax > 0 && seg.MinSeq != prevMax+1 && seg.MaxSeq > delivered {
			return fmt.Errorf("%w: missing sequence %d before segment %d", ErrGap, prevMax+1, seg.ID)
		}
		prevMax = seg.MaxSeq
	}
	if prevMax > 0 && delivered > prevMax {
		return fmt.Errorf("%w: delivered_through %d is beyond durable %d", ErrCorrupt, delivered, prevMax)
	}
	return nil
}

func (b *Buffer) readRangeLocked(from, to uint64) ([]protocol.Event, error) {
	if to > b.durable {
		to = b.durable
	}
	if from > to {
		return nil, nil
	}
	segs, err := b.store.ListSegments()
	if err != nil {
		return nil, err
	}
	sort.Slice(segs, func(i, j int) bool { return segs[i].ID < segs[j].ID })
	var out []protocol.Event
	expect := from
	for _, seg := range segs {
		if seg.MaxSeq < from || (seg.MinSeq > to && seg.MaxSeq > 0) {
			continue
		}
		if seg.State == "corrupt" {
			return nil, fmt.Errorf("%w: segment %d is corrupt; delivery stopped before sequence %d", ErrCorrupt, seg.ID, expect)
		}
		if _, err := os.Stat(seg.Path); err != nil {
			return nil, fmt.Errorf("%w: segment %d is missing: %v", ErrCorrupt, seg.ID, err)
		}
		events, err := b.readIndexedLocked(seg.Path, expect, to)
		if err != nil {
			return nil, fmt.Errorf("%w: segment %d: %v", ErrCorrupt, seg.ID, err)
		}
		for _, ev := range events {
			if ev.Sequence != expect {
				return nil, fmt.Errorf("%w: expected sequence %d, found %d", ErrGap, expect, ev.Sequence)
			}
			out = append(out, ev)
			expect++
		}
		if expect > to {
			break
		}
	}
	if expect != to+1 {
		return nil, fmt.Errorf("%w: range %d-%d ended at %d", ErrGap, from, to, expect-1)
	}
	return out, nil
}

func (b *Buffer) ensureCapacityLocked(need int64) error {
	size, err := b.sizeLocked()
	if err != nil {
		return err
	}
	if size+need > b.opts.MaxSizeBytes {
		return ErrFull
	}
	free, err := freeBytes(b.opts.Dir)
	if err != nil {
		return err
	}
	if free < b.opts.MinFreeDiskBytes {
		return ErrDiskLow
	}
	return nil
}

func (b *Buffer) openNewLocked() error {
	b.segID++
	b.segPath = filepath.Join(b.opts.Dir, fmt.Sprintf("segment-%016d.log", b.segID))
	f, err := os.OpenFile(b.segPath, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	if err := writeHeader(f, b.segID); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := syncDir(b.opts.Dir); err != nil {
		_ = f.Close()
		return err
	}
	b.file = f
	b.minSeq = 0
	b.maxSeq = 0
	b.bytes = headerSize
	b.dirty = false
	return b.persistCatalogLocked("open")
}

func (b *Buffer) syncLocked() error {
	if b.file == nil || !b.dirty {
		return nil
	}
	if err := b.file.Sync(); err != nil {
		return err
	}
	b.dirty = false
	if b.maxSeq > b.durable {
		b.durable = b.maxSeq
	}
	return b.persistCatalogLocked("open")
}

func (b *Buffer) sealLocked() error {
	if b.file == nil {
		return nil
	}
	if err := b.syncLocked(); err != nil {
		return err
	}
	if err := b.file.Close(); err != nil {
		return err
	}
	b.file = nil
	if err := syncDir(b.opts.Dir); err != nil {
		return err
	}
	return b.persistCatalogLocked("sealed")
}

func (b *Buffer) persistCatalogLocked(stateName string) error {
	if b.segPath == "" {
		return nil
	}
	return b.store.UpsertSegment(state.Segment{
		ID: b.segID, Path: b.segPath, MinSeq: b.minSeq, MaxSeq: b.maxSeq, Bytes: b.bytes, State: stateName,
	})
}

func (b *Buffer) cleanupLocked() error {
	if b.corrupt {
		return b.corruptError()
	}
	delivered, err := b.store.DeliveredThrough()
	if err != nil {
		return err
	}
	segs, err := b.store.ListSegments()
	if err != nil {
		return err
	}
	now := time.Now()
	for _, seg := range segs {
		if seg.State == "open" || seg.State == "corrupt" || seg.MaxSeq == 0 || seg.MaxSeq > delivered {
			continue
		}
		if b.opts.DeliveredGrace > 0 && now.Sub(seg.UpdatedAt) < b.opts.DeliveredGrace {
			if seg.State != "delivered" {
				seg.State = "delivered"
				if err := b.store.UpsertSegment(seg); err != nil {
					return err
				}
			}
			continue
		}
		if err := os.Remove(seg.Path); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := syncDir(b.opts.Dir); err != nil {
			return err
		}
		if err := b.store.DeleteSegment(seg.ID); err != nil {
			return err
		}
	}
	return nil
}

func (b *Buffer) sizeLocked() (int64, error) {
	segs, err := b.store.ListSegments()
	if err != nil {
		return 0, err
	}
	var total int64
	for _, seg := range segs {
		if seg.State == "delivered" {
			continue
		}
		total += seg.Bytes
	}
	return total, nil
}

func (b *Buffer) markCorrupt(err error) {
	b.corrupt = true
	if b.corruptErr == nil {
		b.corruptErr = err
	}
}

func (b *Buffer) corruptError() error {
	if b.corruptErr != nil {
		return b.corruptErr
	}
	return ErrCorrupt
}

func writeHeader(f *os.File, id int64) error {
	var hdr [headerSize]byte
	copy(hdr[0:8], headerMagic[:])
	binary.LittleEndian.PutUint32(hdr[8:12], 1)
	binary.LittleEndian.PutUint64(hdr[16:24], uint64(id))
	binary.LittleEndian.PutUint64(hdr[24:32], uint64(time.Now().UTC().UnixNano()))
	_, err := f.Write(hdr[:])
	return err
}

func writeRecord(f *os.File, payload []byte) error {
	var hdr [12]byte
	binary.LittleEndian.PutUint32(hdr[0:4], recordMagic)
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(len(payload)))
	binary.LittleEndian.PutUint32(hdr[8:12], crc32.Checksum(payload, crcTable))
	if _, err := f.Write(hdr[:]); err != nil {
		return err
	}
	_, err := f.Write(payload)
	return err
}

func scanAndRepair(path string) (uint64, uint64, int64, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0o640)
	if err != nil {
		return 0, 0, 0, err
	}
	defer f.Close()
	var hdr [headerSize]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return 0, 0, 0, err
	}
	if string(hdr[0:8]) != string(headerMagic[:]) {
		return 0, 0, 0, ErrCorrupt
	}
	var minSeq, maxSeq uint64
	good := int64(headerSize)
	for {
		var rh [12]byte
		nread, err := io.ReadFull(f, rh[:])
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			// Torn header at the tail can be truncated. Bytes already validated stay.
			break
		}
		if err != nil {
			return minSeq, maxSeq, good, err
		}
		_ = nread
		if binary.LittleEndian.Uint32(rh[0:4]) != recordMagic {
			return minSeq, maxSeq, good, ErrCorrupt
		}
		n := binary.LittleEndian.Uint32(rh[4:8])
		want := binary.LittleEndian.Uint32(rh[8:12])
		if n == 0 || n > maxPayload {
			return minSeq, maxSeq, good, fmt.Errorf("%w: invalid record length %d", ErrCorrupt, n)
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(f, payload); err != nil {
			// Incomplete payload at EOF is a torn tail.
			break
		}
		if crc32.Checksum(payload, crcTable) != want {
			var extra [1]byte
			if _, peekErr := f.Read(extra[:]); peekErr == nil {
				return minSeq, maxSeq, good, fmt.Errorf("%w: crc mismatch before later bytes", ErrCorrupt)
			}
			break
		}
		var ev protocol.Event
		if err := json.Unmarshal(payload, &ev); err != nil {
			return minSeq, maxSeq, good, fmt.Errorf("%w: invalid record json", ErrCorrupt)
		}
		if ev.Sequence == 0 {
			return minSeq, maxSeq, good, fmt.Errorf("%w: record missing sequence", ErrCorrupt)
		}
		if maxSeq > 0 && ev.Sequence != maxSeq+1 {
			return minSeq, maxSeq, good, fmt.Errorf("%w: sequence %d follows %d", ErrCorrupt, ev.Sequence, maxSeq)
		}
		if minSeq == 0 {
			minSeq = ev.Sequence
		}
		maxSeq = ev.Sequence
		good += int64(12 + n)
	}
	info, err := f.Stat()
	if err != nil {
		return minSeq, maxSeq, good, err
	}
	if info.Size() != good {
		// Only a torn tail may be truncated. Middle corruption returns earlier
		// without changing the file.
		if err := f.Truncate(good); err != nil {
			return minSeq, maxSeq, good, err
		}
		if err := f.Sync(); err != nil {
			return minSeq, maxSeq, good, err
		}
	}
	return minSeq, maxSeq, good, nil
}

func (b *Buffer) readIndexedLocked(path string, from, to uint64) ([]protocol.Event, error) {
	index := b.indexes[path]
	if index == nil {
		index = map[uint64]int64{}
		b.indexes[path] = index
	}
	if _, ok := index[from]; !ok {
		built, err := buildIndex(path)
		if err != nil {
			return nil, err
		}
		b.indexes[path] = built
		index = built
	}
	start, ok := index[from]
	if !ok {
		return nil, fmt.Errorf("%w: sequence %d is not indexed in %s", ErrGap, from, path)
	}
	return readSegmentFrom(path, start, from, to)
}

func buildIndex(path string) (map[uint64]int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(headerSize, io.SeekStart); err != nil {
		return nil, err
	}
	index := map[uint64]int64{}
	var prev uint64
	for {
		offset, err := f.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, err
		}
		var rh [12]byte
		_, err = io.ReadFull(f, rh[:])
		if errors.Is(err, io.EOF) {
			return index, nil
		}
		if err != nil {
			return nil, err
		}
		n := binary.LittleEndian.Uint32(rh[4:8])
		if n == 0 || n > maxPayload {
			return nil, fmt.Errorf("%w: invalid record length %d", ErrCorrupt, n)
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(f, payload); err != nil {
			return nil, fmt.Errorf("%w: incomplete record payload", ErrCorrupt)
		}
		if crc32.Checksum(payload, crcTable) != binary.LittleEndian.Uint32(rh[8:12]) {
			return nil, ErrCorrupt
		}
		var ev protocol.Event
		if err := json.Unmarshal(payload, &ev); err != nil {
			return nil, err
		}
		if prev > 0 && ev.Sequence != prev+1 {
			return nil, fmt.Errorf("%w: sequence %d follows %d", ErrCorrupt, ev.Sequence, prev)
		}
		prev = ev.Sequence
		index[ev.Sequence] = offset
	}
}

func readSegment(path string) ([]protocol.Event, error) {
	return readSegmentRange(path, 0, ^uint64(0))
}

func readSegmentFrom(path string, offset int64, from, to uint64) ([]protocol.Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	var out []protocol.Event
	expect := from
	for expect <= to {
		var rh [12]byte
		_, err := io.ReadFull(f, rh[:])
		if err != nil {
			return nil, err
		}
		if binary.LittleEndian.Uint32(rh[0:4]) != recordMagic {
			return nil, fmt.Errorf("%w: bad record magic", ErrCorrupt)
		}
		n := binary.LittleEndian.Uint32(rh[4:8])
		want := binary.LittleEndian.Uint32(rh[8:12])
		if n == 0 || n > maxPayload {
			return nil, fmt.Errorf("%w: invalid record length %d", ErrCorrupt, n)
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(f, payload); err != nil {
			return nil, fmt.Errorf("%w: incomplete record payload", ErrCorrupt)
		}
		if crc32.Checksum(payload, crcTable) != want {
			return nil, ErrCorrupt
		}
		var ev protocol.Event
		if err := json.Unmarshal(payload, &ev); err != nil {
			return nil, err
		}
		if ev.Sequence != expect {
			return nil, fmt.Errorf("%w: expected sequence %d, found %d", ErrGap, expect, ev.Sequence)
		}
		out = append(out, ev)
		expect++
	}
	return out, nil
}

func readSegmentRange(path string, from, to uint64) ([]protocol.Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var hdr [headerSize]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return nil, err
	}
	if string(hdr[0:8]) != string(headerMagic[:]) {
		return nil, ErrCorrupt
	}
	var out []protocol.Event
	var prev uint64
	for {
		var rh [12]byte
		_, err := io.ReadFull(f, rh[:])
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("%w: incomplete record header", ErrCorrupt)
		}
		if err != nil {
			return nil, err
		}
		if binary.LittleEndian.Uint32(rh[0:4]) != recordMagic {
			return nil, fmt.Errorf("%w: bad record magic", ErrCorrupt)
		}
		n := binary.LittleEndian.Uint32(rh[4:8])
		want := binary.LittleEndian.Uint32(rh[8:12])
		if n == 0 || n > maxPayload {
			return nil, fmt.Errorf("%w: invalid record length %d", ErrCorrupt, n)
		}
		payload := make([]byte, n)
		if _, err := io.ReadFull(f, payload); err != nil {
			return nil, fmt.Errorf("%w: incomplete record payload", ErrCorrupt)
		}
		if crc32.Checksum(payload, crcTable) != want {
			return nil, ErrCorrupt
		}
		var ev protocol.Event
		if err := json.Unmarshal(payload, &ev); err != nil {
			return nil, err
		}
		if prev > 0 && ev.Sequence != prev+1 {
			return nil, fmt.Errorf("%w: sequence %d follows %d", ErrCorrupt, ev.Sequence, prev)
		}
		prev = ev.Sequence
		if ev.Sequence < from {
			continue
		}
		if ev.Sequence > to {
			return out, nil
		}
		out = append(out, ev)
		if ev.Sequence == to {
			return out, nil
		}
	}
}

func parseSegmentID(name string) (int64, bool) {
	var id int64
	_, err := fmt.Sscanf(name, "segment-%d.log", &id)
	return id, err == nil && id > 0
}

func estimate(events []protocol.Event) int64 {
	var n int64
	for _, ev := range events {
		n += int64(len(ev.RawMessage) + 512)
	}
	return n
}

func freeBytes(path string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
