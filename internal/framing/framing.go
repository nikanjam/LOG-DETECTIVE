package framing

import "bytes"

// Framer holds an incomplete trailing line between reads.
type Framer struct {
	partial []byte
	max     int
}

type Record struct {
	Bytes     []byte
	Start     int64
	End       int64
	Truncated bool
}

func New(maxRecordBytes int) *Framer {
	return &Framer{max: maxRecordBytes}
}

func (f *Framer) PartialLen() int { return len(f.partial) }

func (f *Framer) Reset() { f.partial = f.partial[:0] }

// Push consumes data that begins at file offset start.
// Complete records end at a newline. The newline is not included in the record.
func (f *Framer) Push(data []byte, start int64) []Record {
	var out []Record
	offset := start
	for len(data) > 0 {
		idx := bytes.IndexByte(data, '\n')
		if idx < 0 {
			f.partial = append(f.partial, data...)
			if len(f.partial) > f.max {
				recStart := offset - int64(len(f.partial)-len(data))
				chunk := make([]byte, f.max)
				copy(chunk, f.partial[:f.max])
				out = append(out, Record{Bytes: chunk, Start: recStart, End: recStart + int64(f.max), Truncated: true})
				f.partial = f.partial[:0]
			}
			break
		}
		line := data[:idx]
		recStart := offset - int64(len(f.partial))
		combined := line
		if len(f.partial) > 0 {
			combined = append(append([]byte{}, f.partial...), line...)
			f.partial = f.partial[:0]
		}
		truncated := false
		if len(combined) > f.max {
			combined = combined[:f.max]
			truncated = true
		}
		end := offset + int64(idx) + 1
		copied := make([]byte, len(combined))
		copy(copied, combined)
		out = append(out, Record{Bytes: copied, Start: recStart, End: end, Truncated: truncated})
		data = data[idx+1:]
		offset = end
	}
	return out
}
