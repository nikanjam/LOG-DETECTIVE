package framing

import "testing"

func TestPartialLineAcrossWrites(t *testing.T) {
	f := New(1024)
	first := f.Push([]byte("2026-12-19 10:00:00 ERROR upstream timed"), 0)
	if len(first) != 0 {
		t.Fatalf("emitted incomplete record: %+v", first)
	}
	second := f.Push([]byte(" out\n"), 40)
	if len(second) != 1 {
		t.Fatalf("expected one record, got %d", len(second))
	}
	if string(second[0].Bytes) != "2026-12-19 10:00:00 ERROR upstream timed out" {
		t.Fatalf("got %q", second[0].Bytes)
	}
	if second[0].Start != 0 || second[0].End != 45 {
		t.Fatalf("offsets start=%d end=%d", second[0].Start, second[0].End)
	}
}

func TestMaxRecordTruncates(t *testing.T) {
	f := New(8)
	recs := f.Push([]byte("0123456789abcdef\n"), 0)
	if len(recs) != 1 || !recs[0].Truncated || string(recs[0].Bytes) != "01234567" {
		t.Fatalf("unexpected truncation: %+v", recs)
	}
}
