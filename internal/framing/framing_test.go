package framing

import (
	"strings"
	"testing"
)

func TestPartialLineAcrossWrites(t *testing.T) {
	f := New(1024)
	if recs := f.Push([]byte("2026-12-19 10:00:00 ERROR upstream timed"), 0); len(recs) != 0 {
		t.Fatalf("emitted incomplete record: %+v", recs)
	}
	recs := f.Push([]byte(" out\n"), 40)
	if len(recs) != 1 || string(recs[0].Bytes) != "2026-12-19 10:00:00 ERROR upstream timed out" {
		t.Fatalf("got %+v", recs)
	}
	if recs[0].Start != 0 || recs[0].End != 45 {
		t.Fatalf("offsets start=%d end=%d", recs[0].Start, recs[0].End)
	}
}

func TestOversizedAcrossReadsEmitsOneTruncatedRecord(t *testing.T) {
	f := New(8)
	if recs := f.Push([]byte("0123456789"), 0); len(recs) != 0 {
		t.Fatalf("fragment emitted before newline: %+v", recs)
	}
	if !f.Discarding() || f.PartialLen() != 8 {
		t.Fatalf("discard state partial=%d discarding=%v", f.PartialLen(), f.Discarding())
	}
	recs := f.Push([]byte("abcdef\nNEXT\n"), 10)
	if len(recs) != 2 {
		t.Fatalf("got %d records", len(recs))
	}
	if !recs[0].Truncated || string(recs[0].Bytes) != "01234567" {
		t.Fatalf("truncated record = %+v", recs[0])
	}
	if recs[1].Truncated || string(recs[1].Bytes) != "NEXT" {
		t.Fatalf("following record = %+v", recs[1])
	}
}

func TestOversizedInOneReadAndBoundary(t *testing.T) {
	f := New(4)
	recs := f.Push([]byte("abcd\nabcde\n"), 0)
	if len(recs) != 2 {
		t.Fatalf("got %+v", recs)
	}
	if recs[0].Truncated || string(recs[0].Bytes) != "abcd" {
		t.Fatalf("exact max should not truncate: %+v", recs[0])
	}
	if !recs[1].Truncated || string(recs[1].Bytes) != "abcd" {
		t.Fatalf("over max should keep prefix: %+v", recs[1])
	}
}

func TestMultipleOversizedAndCRLFAndEmpty(t *testing.T) {
	f := New(3)
	recs := f.Push([]byte("12345\n\r\nzzzz\nok\n"), 0)
	if len(recs) != 4 {
		t.Fatalf("got %d: %+v", len(recs), recs)
	}
	if !recs[0].Truncated || string(recs[0].Bytes) != "123" {
		t.Fatalf("first %+v", recs[0])
	}
	if recs[1].Truncated || string(recs[1].Bytes) != "" {
		t.Fatalf("empty/CRLF %+v", recs[1])
	}
	if !recs[2].Truncated || string(recs[2].Bytes) != "zzz" {
		t.Fatalf("second oversized %+v", recs[2])
	}
	if string(recs[3].Bytes) != "ok" {
		t.Fatalf("normal %+v", recs[3])
	}
}

func TestRestartRereadDoesNotDuplicateWhenCallerRewinds(t *testing.T) {
	// The collector checkpoints the start of an incomplete record and rereads it.
	f := New(8)
	_ = f.Push([]byte("partial-oversize-line"), 0)
	if f.IncompleteBytes() != int64(len("partial-oversize-line")) {
		t.Fatalf("incomplete bytes = %d", f.IncompleteBytes())
	}
	restarted := New(8)
	recs := restarted.Push([]byte("partial-oversize-line\n"), 0)
	if len(recs) != 1 || !recs[0].Truncated || string(recs[0].Bytes) != "partial-" {
		t.Fatalf("restart framing %+v", recs)
	}
	if strings.Contains(string(recs[0].Bytes), "\n") {
		t.Fatal("newline leaked into record")
	}
}
