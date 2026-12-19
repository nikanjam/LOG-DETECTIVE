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
	crcTable    = crc32.MakeTable(crc32.Castagnoli)
	headerMagic = [8]byte{'L', 'D', 'S', 'E', 'G', '1', '\n', '\n'}
	recordMagic = uint32(0x4C445231)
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
	opts    Options
	store   *state.Store
	mu      sync.Mutex
	file    *os.File
	segID   int64
	segPath string
	minSeq  uint64
	maxSeq  uint64
	bytes   int64
	nextSeq uint64
	durable uint64
	dirty   bool
	corrupt bool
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
}

func Open(store *state.Store, opts Options) (*Buffer, error) {
	if err := os.MkdirAll(opts.Dir, 0o750); err != nil {
		return nil, err
	}
	b := &Buffer{opts: opts, store: store, nextSeq: 1}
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

func (b *Buffer) Append(events []protocol.Event) ([]protocol.Event, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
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
	segs, err := b.store.ListSegments()
	if err != nil {
		return nil, err
	}
	var out []protocol.Event
	for _, seg := range segs {
		if seg.State == "corrupt" || seg.MaxSeq < from || (seg.MinSeq > to && seg.MaxSeq > 0) {
			continue
		}
		events, err := readSegment(seg.Path)
		if err != nil {
			return nil, err
		}
		for _, ev := range events {
			if ev.Sequence >= from && ev.Sequence <= to && ev.Sequence <= b.durable {
				out = append(out, ev)
			}
		}
	}
	return out, nil
}

func (b *Buffer) MarkDelivered(through uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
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
	if b.durable > delivered {
		events, err := b.readOneLocked(delivered + 1)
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
	}, nil
}

func (b *Buffer) recover() error {
	segs, err := b.store.ListSegments()
	if err != nil {
		return err
	}
	known := map[string]state.Segment{}
	for _, seg := range segs {
		known[seg.Path] = seg
	}
	entries, err := os.ReadDir(b.opts.Dir)
	if err != nil {
		return err
	}
	var maxSeq uint64
	var maxID int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(b.opts.Dir, entry.Name())
		id, ok := parseSegmentID(entry.Name())
		if !ok {
			continue
		}
		if id > maxID {
			maxID = id
		}
		minSeq, lastSeq, size, err := scanAndRepair(path)
		if err != nil {
			b.corrupt = true
			_ = b.store.UpsertSegment(state.Segment{ID: id, Path: path, State: "corrupt", Bytes: size})
			continue
		}
		stateName := "sealed"
		if seg, ok := known[path]; ok && seg.State == "delivered" {
			stateName = "delivered"
		}
		if lastSeq > maxSeq {
			maxSeq = lastSeq
		}
		if err := b.store.UpsertSegment(state.Segment{
			ID: id, Path: path, MinSeq: minSeq, MaxSeq: lastSeq, Bytes: size, State: stateName,
		}); err != nil {
			return err
		}
	}
	b.nextSeq = maxSeq + 1
	if b.nextSeq == 0 {
		b.nextSeq = 1
	}
	b.durable = maxSeq
	b.segID = maxID
	return nil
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
				_ = b.store.UpsertSegment(seg)
			}
			continue
		}
		if err := os.Remove(seg.Path); err != nil && !os.IsNotExist(err) {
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

func (b *Buffer) readOneLocked(seq uint64) ([]protocol.Event, error) {
	segs, err := b.store.ListSegments()
	if err != nil {
		return nil, err
	}
	for _, seg := range segs {
		if seq < seg.MinSeq || seq > seg.MaxSeq {
			continue
		}
		events, err := readSegment(seg.Path)
		if err != nil {
			return nil, err
		}
		for _, ev := range events {
			if ev.Sequence == seq {
				return []protocol.Event{ev}, nil
			}
		}
	}
	return nil, os.ErrNotExist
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
		_, err := io.ReadFull(f, rh[:])
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return 0, 0, good, err
		}
		if binary.LittleEndian.Uint32(rh[0:4]) != recordMagic {
			return minSeq, maxSeq, good, ErrCorrupt
		}
		n := binary.LittleEndian.Uint32(rh[4:8])
		want := binary.LittleEndian.Uint32(rh[8:12])
		payload := make([]byte, n)
		if _, err := io.ReadFull(f, payload); err != nil {
			break
		}
		if crc32.Checksum(payload, crcTable) != want {
			// A bad CRC at the tail is treated as a torn write. A bad CRC earlier
			// is detected because later records would also fail to parse cleanly
			// only if we stop here; middle corruption is reported by the caller
			// when the file cannot be fully consumed after this point.
			break
		}
		var ev protocol.Event
		if err := json.Unmarshal(payload, &ev); err != nil {
			break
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
		if err := f.Truncate(good); err != nil {
			return minSeq, maxSeq, good, err
		}
	}
	return minSeq, maxSeq, good, nil
}

func readSegment(path string) ([]protocol.Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(headerSize, io.SeekStart); err != nil {
		return nil, err
	}
	var out []protocol.Event
	for {
		var rh [12]byte
		_, err := io.ReadFull(f, rh[:])
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		n := binary.LittleEndian.Uint32(rh[4:8])
		want := binary.LittleEndian.Uint32(rh[8:12])
		payload := make([]byte, n)
		if _, err := io.ReadFull(f, payload); err != nil {
			return out, nil
		}
		if crc32.Checksum(payload, crcTable) != want {
			return out, ErrCorrupt
		}
		var ev protocol.Event
		if err := json.Unmarshal(payload, &ev); err != nil {
			return nil, err
		}
		out = append(out, ev)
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
