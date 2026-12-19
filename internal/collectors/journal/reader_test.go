package journal

import (
	"testing"
	"time"
)

type fakeReader struct {
	entries []Entry
	idx     int
}

func (f *fakeReader) Open() error { f.idx = -1; return nil }
func (f *fakeReader) SeekCursor(cursor string) error {
	for i, e := range f.entries {
		if e.Cursor == cursor {
			f.idx = i - 1
			return nil
		}
	}
	f.idx = -1
	return nil
}
func (f *fakeReader) Next() (bool, error) {
	if f.idx+1 >= len(f.entries) {
		return false, nil
	}
	f.idx++
	return true, nil
}
func (f *fakeReader) Current() (Entry, error)  { return f.entries[f.idx], nil }
func (f *fakeReader) Wait(time.Duration) error { return nil }
func (f *fakeReader) Close() error             { return nil }

func TestResumeSkipsSavedCursor(t *testing.T) {
	fr := &fakeReader{entries: []Entry{
		{Cursor: "c1", Message: "one", Transport: "kernel"},
		{Cursor: "c2", Message: "two", Transport: "kernel"},
	}}
	c := NewCollector(fr, "agent", "src", "host", "boot")
	c.Restore("c1")
	gap, err := c.Start()
	if err != nil || gap {
		t.Fatalf("start gap=%v err=%v", gap, err)
	}
	events, cursor, err := c.ReadBatch(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].RawMessage != "two" || cursor != "c2" {
		t.Fatalf("resume replayed or missed: %+v cursor=%s", events, cursor)
	}
}

func TestMissingCursorReportsGap(t *testing.T) {
	fr := &fakeReader{entries: []Entry{{Cursor: "c2", Message: "two"}}}
	c := NewCollector(fr, "agent", "src", "host", "boot")
	c.Restore("missing")
	gap, err := c.Start()
	if err != nil {
		t.Fatal(err)
	}
	if !gap {
		t.Fatal("expected journal gap")
	}
}
