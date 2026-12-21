package framing

import "bytes"

// Framer turns a byte stream into newline-delimited records.
//
// Oversized-record policy:
//  1. Bytes are retained only up to MaxRecordBytes.
//  2. Once a record exceeds that limit, the framer enters discard-until-newline.
//  3. Remaining bytes of that record are consumed and counted, not stored.
//  4. When the newline arrives, exactly one truncated record is emitted.
//  5. Framing resumes at the next byte.
//
// Incomplete records are never emitted. A restart must reread from the last
// durable record boundary; the framer itself is not a checkpoint.
type Framer struct {
	partial     []byte
	max         int
	discarding  bool
	recordStart int64
	seen        int64
	started     bool
}

type Record struct {
	Bytes     []byte
	Start     int64
	End       int64
	Truncated bool
}

func New(maxRecordBytes int) *Framer {
	if maxRecordBytes < 1 {
		maxRecordBytes = 1
	}
	return &Framer{max: maxRecordBytes}
}

func (f *Framer) PartialLen() int { return len(f.partial) }

func (f *Framer) Discarding() bool { return f.discarding }

// IncompleteBytes is the number of bytes consumed since the last completed record.
func (f *Framer) IncompleteBytes() int64 {
	if !f.started {
		return 0
	}
	return f.seen
}

func (f *Framer) Reset() {
	f.partial = f.partial[:0]
	f.discarding = false
	f.recordStart = 0
	f.seen = 0
	f.started = false
}

// Push consumes data that begins at file offset start.
// Complete records end at '\n'. The newline is not included. A trailing '\r'
// immediately before the newline is stripped.
func (f *Framer) Push(data []byte, start int64) []Record {
	var out []Record
	offset := start
	for len(data) > 0 {
		if !f.started {
			f.recordStart = offset
			f.started = true
			f.seen = 0
		}
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			f.consume(data)
			break
		}
		f.consume(data[:idx])
		end := offset + int64(idx) + 1
		out = append(out, f.finish(end))
		data = data[idx+1:]
		offset = end
	}
	return out
}

func (f *Framer) consume(chunk []byte) {
	f.seen += int64(len(chunk))
	if f.discarding {
		return
	}
	remain := f.max - len(f.partial)
	if remain > len(chunk) {
		remain = len(chunk)
	}
	if remain > 0 {
		f.partial = append(f.partial, chunk[:remain]...)
	}
	if len(chunk) > remain || len(f.partial) > f.max {
		f.discarding = true
		if len(f.partial) > f.max {
			f.partial = f.partial[:f.max]
		}
	}
}

func (f *Framer) finish(end int64) Record {
	line := f.partial
	if len(line) > 0 && line[len(line)-1] == '\r' && !f.discarding {
		line = line[:len(line)-1]
	}
	copied := make([]byte, len(line))
	copy(copied, line)
	rec := Record{Bytes: copied, Start: f.recordStart, End: end, Truncated: f.discarding}
	f.partial = f.partial[:0]
	f.discarding = false
	f.started = false
	f.seen = 0
	return rec
}
