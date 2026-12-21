package file

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/fileid"
	"github.com/nikanjam/LOG-DETECTIVE/internal/framing"
	"github.com/nikanjam/LOG-DETECTIVE/internal/paths"
	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/redaction"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

type Options struct {
	MaxRecordBytes       int
	ReadBufferBytes      int
	MaxReadBytesPerCycle int
	TailFromEndMinBytes  int64
	MaxGenerations       int
	Hostname             string
	BootID               string
	AgentID              string
	AllowRoots           []string
}

type Source struct {
	ID         string
	Path       string
	Service    string
	ParserHint string
}

// Reader tails one file generation. Rotation across generations is owned by Manager.
type Reader struct {
	opts       Options
	src        Source
	file       *os.File
	id         fileid.Identity
	offset     int64
	gen        int64
	framer     *framing.Framer
	redactor   *redaction.Redactor
	status     string
	detail     string
	bootstrap  string
	draining   bool
	idleEOF    int
	openPath   string
	lastReadAt time.Time
}

type ReadResult struct {
	Events      []protocol.Event
	Checkpoint  state.Checkpoint
	Checkpoints []state.Checkpoint
	Closed      []int64
	Status      string
	Detail      string
	Rotated     bool
	Truncated   bool
	Gap         bool
	Operational []protocol.Event
}

func NewReader(src Source, opts Options) *Reader {
	if opts.MaxGenerations < 2 {
		opts.MaxGenerations = 8
	}
	return &Reader{
		opts:     opts,
		src:      src,
		gen:      1,
		framer:   framing.New(opts.MaxRecordBytes),
		redactor: redaction.New(),
		status:   "discovered",
		openPath: src.Path,
	}
}

func (r *Reader) Close() error {
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	return err
}

func (r *Reader) Restore(cp state.Checkpoint) {
	if cp.Generation > 0 {
		r.gen = cp.Generation
	}
	r.offset = cp.Offset
	r.bootstrap = cp.Bootstrap
	r.draining = cp.State == "draining"
	if cp.Path != "" {
		r.openPath = cp.Path
	}
	r.id = fileid.Identity{Path: cp.Path, Device: cp.Device, Inode: cp.Inode, Fingerprint: cp.Fingerprint}
	if r.draining {
		r.status = "draining"
	}
}

func (r *Reader) Generation() int64 { return r.gen }
func (r *Reader) Status() string    { return r.status }
func (r *Reader) Detail() string    { return r.detail }
func (r *Reader) Identity() fileid.Identity {
	return r.id
}
func (r *Reader) LastReadAt() time.Time { return r.lastReadAt }

func (r *Reader) MarkDraining() {
	r.draining = true
	r.status = "draining"
	r.detail = "generation draining"
}

func (r *Reader) ReadAvailable() (ReadResult, error) {
	if err := r.ensureOpen(); err != nil {
		return ReadResult{Status: r.status, Detail: r.detail}, err
	}
	rotated, truncated, gap, err := r.reconcileIdentity()
	if err != nil {
		return ReadResult{Status: r.status, Detail: r.detail, Rotated: rotated, Truncated: truncated, Gap: gap}, err
	}
	events, err := r.readLimit(r.opts.MaxReadBytesPerCycle)
	res := ReadResult{
		Events:     events,
		Checkpoint: r.checkpoint(),
		Status:     r.status,
		Detail:     r.detail,
		Rotated:    rotated,
		Truncated:  truncated,
		Gap:        gap,
	}
	if err != nil {
		res.Status = "error"
		res.Detail = err.Error()
		return res, err
	}
	return res, nil
}

func (r *Reader) Drain() (ReadResult, error) {
	var all []protocol.Event
	var last ReadResult
	for {
		res, err := r.ReadAvailable()
		last = res
		all = append(all, res.Events...)
		if err != nil {
			last.Events = all
			return last, err
		}
		if len(res.Events) == 0 {
			last.Events = all
			return last, nil
		}
	}
}

func (r *Reader) ensureOpen() error {
	if r.file != nil {
		return nil
	}
	path := r.openPath
	if path == "" {
		path = r.src.Path
	}
	f, err := r.openGeneration(path)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			r.status = "permission_denied"
		} else if os.IsNotExist(err) {
			r.status = "missing"
		} else {
			r.status = "error"
		}
		r.detail = err.Error()
		return err
	}
	id, err := fileid.FromFile(r.openPath, f)
	if err != nil {
		_ = f.Close()
		return err
	}
	if r.draining && r.id.Inode != 0 && !fileid.SameFile(r.id, id) {
		_ = f.Close()
		r.status = "missing"
		r.detail = "draining generation inode is no longer available"
		return os.ErrNotExist
	}
	if r.id.Inode != 0 && !fileid.SameFile(r.id, id) && !r.draining {
		r.gen++
		r.offset = 0
		r.framer.Reset()
		r.bootstrap = "beginning"
	}
	if r.id.Inode != 0 && fileid.SameFile(r.id, id) && r.id.Fingerprint != "" && id.Fingerprint != "" && r.id.Fingerprint != id.Fingerprint && id.Size < r.offset {
		r.gen++
		r.offset = 0
		r.framer.Reset()
	}
	if r.offset == 0 && r.bootstrap == "" {
		if id.Size >= r.opts.TailFromEndMinBytes && r.opts.TailFromEndMinBytes > 0 {
			r.offset = id.Size
			r.bootstrap = "tail"
		} else {
			r.bootstrap = "beginning"
		}
	}
	if _, err := f.Seek(r.offset, io.SeekStart); err != nil {
		_ = f.Close()
		return err
	}
	r.file = f
	r.id = id
	if r.draining {
		r.status = "draining"
	} else {
		r.status = "active"
	}
	r.detail = ""
	return nil
}

func (r *Reader) open(path string) (*os.File, error) {
	if len(r.opts.AllowRoots) > 0 {
		return paths.OpenAllowed(path, r.opts.AllowRoots)
	}
	return os.Open(path)
}

func (r *Reader) openGeneration(path string) (*os.File, error) {
	f, err := r.open(path)
	if err == nil && r.draining && r.id.Inode != 0 {
		id, idErr := fileid.FromFile(path, f)
		if idErr == nil && fileid.SameFile(r.id, id) {
			r.openPath = path
			return f, nil
		}
		_ = f.Close()
		err = os.ErrNotExist
	}
	if err == nil {
		r.openPath = path
		return f, nil
	}
	if r.draining && r.id.Inode != 0 {
		if found, findErr := findInode(r.src.Path, r.id); findErr == nil {
			opened, openErr := r.open(found)
			if openErr == nil {
				r.openPath = found
				return opened, nil
			}
		}
	}
	return nil, err
}

func (r *Reader) reconcileIdentity() (bool, bool, bool, error) {
	if r.file == nil {
		return false, false, false, nil
	}
	if r.draining {
		return false, false, false, nil
	}
	pathID, err := fileid.Stat(r.src.Path)
	if err != nil {
		if os.IsNotExist(err) {
			r.rememberOpenPath()
			r.status = "draining"
			r.detail = "path missing; draining open descriptor"
			r.draining = true
			return true, false, false, nil
		}
		if errors.Is(err, os.ErrPermission) {
			r.status = "permission_denied"
			r.detail = err.Error()
			return false, false, false, err
		}
		return false, false, false, err
	}
	if !fileid.SameFile(r.id, pathID) {
		r.rememberOpenPath()
		r.status = "draining"
		r.detail = "path now names a different inode"
		return true, false, false, nil
	}
	if pathID.Size < r.offset {
		r.gen++
		r.offset = 0
		r.framer.Reset()
		if _, err := r.file.Seek(0, io.SeekStart); err != nil {
			return false, true, false, err
		}
		r.id = pathID
		r.status = "active"
		r.detail = "source truncated"
		return false, true, false, nil
	}
	if r.id.Fingerprint != "" && pathID.Fingerprint != "" && r.id.Fingerprint != pathID.Fingerprint && pathID.Size < r.offset {
		r.gen++
		r.offset = 0
		r.framer.Reset()
		if _, err := r.file.Seek(0, io.SeekStart); err != nil {
			return false, false, true, err
		}
		r.id = pathID
		return false, false, true, nil
	}
	r.id.Size = pathID.Size
	return false, false, false, nil
}

func (r *Reader) readLimit(limit int) ([]protocol.Event, error) {
	if r.file == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = r.opts.ReadBufferBytes
	}
	bufSize := r.opts.ReadBufferBytes
	if bufSize <= 0 {
		bufSize = 4096
	}
	buf := make([]byte, bufSize)
	var events []protocol.Event
	readTotal := 0
	for readTotal < limit {
		want := buf
		remain := limit - readTotal
		if remain < len(buf) {
			want = buf[:remain]
		}
		n, err := r.file.Read(want)
		if n > 0 {
			start := r.offset
			records := r.framer.Push(want[:n], start)
			r.offset += int64(n)
			readTotal += n
			r.lastReadAt = time.Now().UTC()
			r.idleEOF = 0
			for _, rec := range records {
				events = append(events, r.eventFromRecord(rec))
			}
		}
		if errors.Is(err, io.EOF) {
			r.idleEOF++
			break
		}
		if err != nil {
			return events, err
		}
		if n == 0 {
			break
		}
	}
	if len(events) > 0 && !r.draining {
		r.status = "active"
	}
	return events, nil
}

func (r *Reader) fullyDrained() bool {
	if r.file == nil {
		return false
	}
	info, err := r.file.Stat()
	if err != nil {
		return false
	}
	atEnd := r.offset >= info.Size()
	if !atEnd {
		return false
	}
	if r.framer.IncompleteBytes() == 0 {
		return true
	}
	// The writer can no longer append through the original path. After two EOF
	// observations with no growth, the trailing fragment is unrecoverable as a
	// complete record and the generation may close.
	return r.idleEOF >= 3
}

func (r *Reader) eventFromRecord(rec framing.Record) protocol.Event {
	raw := string(rec.Bytes)
	redacted, changed := r.redactor.Apply(raw)
	pos := itoa(rec.Start)
	now := time.Now().UTC()
	return protocol.Event{
		EventID:          protocol.EventID(r.opts.AgentID, r.src.ID, r.gen, pos, redacted),
		SchemaVersion:    protocol.SchemaVersion,
		AgentID:          r.opts.AgentID,
		SourceID:         r.src.ID,
		SourceGeneration: r.gen,
		Hostname:         r.opts.Hostname,
		BootID:           r.opts.BootID,
		Service:          r.src.Service,
		SourceType:       "file",
		Timestamp:        now,
		ObservedAt:       now,
		Message:          redacted,
		RawMessage:       redacted,
		FilePath:         r.src.Path,
		FileDevice:       r.id.Device,
		FileInode:        r.id.Inode,
		FileOffset:       rec.Start,
		FileEndOffset:    rec.End,
		ParserHint:       r.src.ParserHint,
		RedactionApplied: changed,
		Truncated:        rec.Truncated,
	}
}

func (r *Reader) checkpoint() state.Checkpoint {
	committed := r.offset - r.framer.IncompleteBytes()
	stateName := "active"
	if r.draining {
		stateName = "draining"
	}
	path := r.openPath
	if path == "" {
		path = r.src.Path
	}
	return state.Checkpoint{
		SourceID:     r.src.ID,
		Generation:   r.gen,
		Path:         path,
		Device:       r.id.Device,
		Inode:        r.id.Inode,
		Fingerprint:  r.id.Fingerprint,
		Offset:       committed,
		PartialBytes: r.framer.PartialLen(),
		Bootstrap:    r.bootstrap,
		State:        stateName,
	}
}

func (r *Reader) rememberOpenPath() {
	if r.file == nil {
		return
	}
	target, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", r.file.Fd()))
	if err != nil {
		return
	}
	target = trimDeleted(target)
	if filepath.IsAbs(target) {
		r.openPath = target
	}
}

func trimDeleted(path string) string {
	const suffix = " (deleted)"
	if len(path) > len(suffix) && path[len(path)-len(suffix):] == suffix {
		return path[:len(path)-len(suffix)]
	}
	return path
}

func findInode(hint string, id fileid.Identity) (string, error) {
	dir := filepath.Dir(hint)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		candidate := filepath.Join(dir, entry.Name())
		got, err := fileid.Stat(candidate)
		if err != nil {
			continue
		}
		if fileid.SameFile(got, id) {
			return candidate, nil
		}
	}
	return "", os.ErrNotExist
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [32]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
