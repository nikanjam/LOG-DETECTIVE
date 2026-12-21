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
func (f *fakeReader) SeekTail() error {
	f.idx = len(f.entries) - 1
	return nil
}
func (f *fakeReader) TestCursor(cursor string) (bool, error) {
	if f.idx < 0 || f.idx >= len(f.entries) {
		return false, nil
	}
	return f.entries[f.idx].Cursor == cursor, nil
}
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
	events, _, err := c.ReadBatch(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].RawMessage != "two" {
		t.Fatalf("nearest entry after gap was not collected: %+v", events)
	}
}

func TestSourceTimestampUsesJournalRealtime(t *testing.T) {
	when := time.Date(2024, 3, 4, 5, 6, 7, 0, time.UTC)
	fr := &fakeReader{entries: []Entry{{Cursor: "c1", Message: "one", Realtime: when, BootID: "boot-a"}}}
	c := NewCollector(fr, "agent", "src", "host", "boot-now")
	if _, err := c.Start(); err != nil {
		t.Fatal(err)
	}
	// First start seeks to the tail, so the existing entry is not replayed.
	events, _, err := c.ReadBatch(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("bootstrap replayed history: %+v", events)
	}
	c2 := NewCollector(fr, "agent", "src", "host", "boot-now")
	c2.Restore("c1")
	if _, err := c2.Start(); err != nil {
		t.Fatal(err)
	}
	// Restored cursor is positioned on the saved entry; the next read advances.
	fr.entries = append(fr.entries, Entry{Cursor: "c2", Message: "two", Realtime: when, BootID: "boot-b", Transport: "kernel"})
	events, _, err = c2.ReadBatch(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || !events[0].Timestamp.Equal(when) || events[0].BootID != "boot-b" || events[0].Service != "kernel" {
		t.Fatalf("journal metadata %+v", events)
	}
	if events[0].ObservedAt.Equal(when) {
		t.Fatal("observed timestamp should be collection time, not source time")
	}
}
