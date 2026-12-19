package file

import (
	"errors"
	"io"
	"os"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/fileid"
	"github.com/nikanjam/LOG-DETECTIVE/internal/framing"
	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/redaction"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

type Options struct {
	MaxRecordBytes       int
	ReadBufferBytes      int
	MaxReadBytesPerCycle int
	TailFromEndMinBytes  int64
	Hostname             string
	BootID               string
	AgentID              string
}

type Source struct {
	ID         string
	Path       string
	Service    string
	ParserHint string
}

type Reader struct {
	opts      Options
	src       Source
	file      *os.File
	id        fileid.Identity
	offset    int64
	gen       int64
	framer    *framing.Framer
	redactor  *redaction.Redactor
	status    string
	detail    string
	bootstrap string
}

type ReadResult struct {
	Events     []protocol.Event
	Checkpoint state.Checkpoint
	Status     string
	Detail     string
	Rotated    bool
	Truncated  bool
	Gap        bool
}

func NewReader(src Source, opts Options) *Reader {
	return &Reader{
		opts:     opts,
		src:      src,
		gen:      1,
		framer:   framing.New(opts.MaxRecordBytes),
		redactor: redaction.New(),
		status:   "idle",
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
	r.id = fileid.Identity{Path: cp.Path, Device: cp.Device, Inode: cp.Inode, Fingerprint: cp.Fingerprint}
}

func (r *Reader) ReadAvailable() (ReadResult, error) {
	if err := r.ensureOpen(); err != nil {
		return ReadResult{Status: r.status, Detail: r.detail}, err
	}
	rotated, truncated, gap, drained, err := r.reconcileIdentity()
	if err != nil {
		return ReadResult{Events: drained, Status: r.status, Detail: err.Error(), Rotated: rotated, Truncated: truncated, Gap: gap}, err
	}
	events, err := r.readChunk()
	if err != nil {
		return ReadResult{Events: append(drained, events...), Status: "error", Detail: err.Error()}, err
	}
	return ReadResult{
		Events:     append(drained, events...),
		Checkpoint: r.checkpoint(),
		Status:     r.status,
		Detail:     r.detail,
		Rotated:    rotated,
		Truncated:  truncated,
		Gap:        gap,
	}, nil
}

func (r *Reader) Drain() (ReadResult, error) {
	var all []protocol.Event
	for {
		res, err := r.ReadAvailable()
		if err != nil {
			res.Events = append(all, res.Events...)
			return res, err
		}
		all = append(all, res.Events...)
		if len(res.Events) == 0 {
			res.Events = all
			return res, nil
		}
	}
}

func (r *Reader) ensureOpen() error {
	if r.file != nil {
		return nil
	}
	f, err := os.Open(r.src.Path)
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
	id, err := fileid.FromFile(r.src.Path, f)
	if err != nil {
		_ = f.Close()
		return err
	}
	if r.id.Inode != 0 && !fileid.SameFile(r.id, id) {
		r.gen++
		r.offset = 0
		r.framer.Reset()
	}
	if r.id.Inode != 0 && fileid.SameFile(r.id, id) && r.id.Fingerprint != "" && id.Fingerprint != "" && r.id.Fingerprint != id.Fingerprint && id.Size < r.offset {
		// Same inode number with a different first line and a size below the
		// saved offset is treated as reuse or rewrite.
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
	r.status = "active"
	r.detail = ""
	return nil
}

func (r *Reader) reconcileIdentity() (bool, bool, bool, []protocol.Event, error) {
	pathID, err := fileid.Stat(r.src.Path)
	if err != nil {
		if os.IsNotExist(err) {
			// Keep the open descriptor so a renamed or unlinked inode can be drained.
			r.status = "draining"
			r.detail = "path missing; draining open descriptor"
			return true, false, false, nil, nil
		}
		if errors.Is(err, os.ErrPermission) {
			r.status = "permission_denied"
			r.detail = err.Error()
			return false, false, false, nil, err
		}
		return false, false, false, nil, err
	}
	if r.file != nil && !fileid.SameFile(r.id, pathID) {
		drained, err := r.readChunk()
		if err != nil && !errors.Is(err, io.EOF) {
			return true, false, false, drained, err
		}
		_ = r.Close()
		r.gen++
		r.offset = 0
		r.bootstrap = "beginning"
		r.framer.Reset()
		r.id = fileid.Identity{}
		return true, false, false, drained, r.ensureOpen()
	}
	if pathID.Size < r.offset {
		r.gen++
		r.offset = 0
		r.framer.Reset()
		if r.file != nil {
			if _, err := r.file.Seek(0, io.SeekStart); err != nil {
				return false, true, false, nil, err
			}
		}
		r.id = pathID
		r.status = "active"
		r.detail = "source truncated"
		return false, true, false, nil, nil
	}
	if r.id.Fingerprint != "" && pathID.Fingerprint != "" && r.id.Fingerprint != pathID.Fingerprint && pathID.Size < r.offset {
		r.gen++
		r.offset = 0
		r.framer.Reset()
		if r.file != nil {
			if _, err := r.file.Seek(0, io.SeekStart); err != nil {
				return false, false, true, nil, err
			}
		}
		r.id = pathID
		return false, false, true, nil, nil
	}
	r.id.Size = pathID.Size
	return false, false, false, nil, nil
}

func (r *Reader) readChunk() ([]protocol.Event, error) {
	if r.file == nil {
		return nil, nil
	}
	buf := make([]byte, r.opts.ReadBufferBytes)
	var events []protocol.Event
	readTotal := 0
	for readTotal < r.opts.MaxReadBytesPerCycle {
		n, err := r.file.Read(buf)
		if n > 0 {
			start := r.offset
			records := r.framer.Push(buf[:n], start)
			r.offset += int64(n)
			readTotal += n
			for _, rec := range records {
				events = append(events, r.eventFromRecord(rec))
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return events, err
		}
		if n == 0 {
			break
		}
	}
	if len(events) > 0 {
		r.status = "active"
	}
	return events, nil
}

func (r *Reader) eventFromRecord(rec framing.Record) protocol.Event {
	raw := string(rec.Bytes)
	redacted, changed := r.redactor.Apply(raw)
	pos := itoa(rec.Start)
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
		ObservedAt:       time.Now().UTC(),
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
	// Offset stored is the next unread byte, including a trailing partial line.
	// The partial line is not emitted, and restart rereads from the last complete
	// record by subtracting the in-memory partial length from the file offset.
	committed := r.offset - int64(r.framer.PartialLen())
	return state.Checkpoint{
		SourceID:     r.src.ID,
		Generation:   r.gen,
		Path:         r.src.Path,
		Device:       r.id.Device,
		Inode:        r.id.Inode,
		Fingerprint:  r.id.Fingerprint,
		Offset:       committed,
		PartialBytes: r.framer.PartialLen(),
		Bootstrap:    r.bootstrap,
	}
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
