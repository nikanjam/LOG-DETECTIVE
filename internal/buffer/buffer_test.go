package buffer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

func testBuffer(t *testing.T, max int64) (*Buffer, *state.Store, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := state.Open(filepath.Join(dir, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	buf, err := Open(store, Options{
		Dir:              filepath.Join(dir, "buffer"),
		MaxSizeBytes:     max,
		WarnSizeBytes:    max / 2,
		MinFreeDiskBytes: 1,
		SegmentMaxBytes:  1 << 20,
		DeliveredGrace:   0,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = buf.Close() })
	return buf, store, dir
}

func sample(msg string) protocol.Event {
	return protocol.Event{
		EventID:    protocol.EventID("agent", "src", 1, msg, msg),
		RawMessage: msg,
		Message:    msg,
		ObservedAt: time.Now().UTC(),
		SourceID:   "src",
		AgentID:    "agent",
	}
}

func TestAppendSyncAndReplay(t *testing.T) {
	buf, store, dir := testBuffer(t, 8<<20)
	events, err := buf.Append([]protocol.Event{sample("one"), sample("two")})
	if err != nil {
		t.Fatal(err)
	}
	if buf.DurableSeq() != 0 {
		t.Fatal("sequence became durable before sync")
	}
	if err := buf.Sync(); err != nil {
		t.Fatal(err)
	}
	if buf.DurableSeq() != events[1].Sequence {
		t.Fatalf("durable seq = %d", buf.DurableSeq())
	}
	if err := buf.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store, Options{
		Dir: filepath.Join(dir, "buffer"), MaxSizeBytes: 8 << 20, WarnSizeBytes: 4 << 20,
		MinFreeDiskBytes: 1, SegmentMaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.ReadRange(1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].RawMessage != "one" || got[1].RawMessage != "two" {
		t.Fatalf("replay mismatch: %+v", got)
	}
}

func TestTornTailRecovery(t *testing.T) {
	buf, store, dir := testBuffer(t, 8<<20)
	if _, err := buf.Append([]protocol.Event{sample("keep")}); err != nil {
		t.Fatal(err)
	}
	if err := buf.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := buf.Close(); err != nil {
		t.Fatal(err)
	}
	segs, err := store.ListSegments()
	if err != nil || len(segs) == 0 {
		t.Fatalf("segments: %v %v", segs, err)
	}
	f, err := os.OpenFile(segs[0].Path, os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	reopened, err := Open(store, Options{
		Dir: filepath.Join(dir, "buffer"), MaxSizeBytes: 8 << 20, WarnSizeBytes: 4 << 20,
		MinFreeDiskBytes: 1, SegmentMaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.ReadRange(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].RawMessage != "keep" {
		t.Fatalf("torn recovery failed: %+v", got)
	}
}

func TestBufferFullDoesNotDelete(t *testing.T) {
	buf, _, _ := testBuffer(t, 900)
	_, err := buf.Append([]protocol.Event{sample("abcdefghijklmnopqrstuvwxyz0123456789")})
	if err != nil {
		t.Fatal(err)
	}
	if err := buf.Sync(); err != nil {
		t.Fatal(err)
	}
	_, err = buf.Append([]protocol.Event{sample("this record should not fit because the buffer max is tiny and the first record already consumed space xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx")})
	if err != ErrFull {
		stats, _ := buf.Stats()
		t.Fatalf("expected ErrFull, got %v size=%d", err, stats.SizeBytes)
	}
	got, err := buf.ReadRange(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatal("full buffer deleted undelivered data")
	}
}

func TestAckRequiredBeforeCleanup(t *testing.T) {
	buf, _, _ := testBuffer(t, 8<<20)
	if _, err := buf.Append([]protocol.Event{sample("ack-me")}); err != nil {
		t.Fatal(err)
	}
	if err := buf.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := buf.MarkDelivered(1); err != nil {
		t.Fatal(err)
	}
	stats, err := buf.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.DeliveredSeq != 1 {
		t.Fatalf("delivered = %d", stats.DeliveredSeq)
	}
}
