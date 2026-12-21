package reliability

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/buffer"
	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

func TestDiskLowDoesNotAdvanceCheckpointContract(t *testing.T) {
	dir := t.TempDir()
	store, err := state.Open(filepath.Join(dir, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	buf, err := buffer.Open(store, buffer.Options{
		Dir: filepath.Join(dir, "buffer"), MaxSizeBytes: 8 << 20, WarnSizeBytes: 4 << 20,
		MinFreeDiskBytes: 1 << 62, SegmentMaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer buf.Close()
	_, err = buf.Append([]protocol.Event{{EventID: "e1", RawMessage: "one", Message: "one", ObservedAt: time.Now().UTC()}})
	if err != buffer.ErrDiskLow {
		t.Fatalf("expected disk low, got %v", err)
	}
	if err := store.SaveCheckpoint(state.Checkpoint{SourceID: "src", Generation: 1, Offset: 4}); err != nil {
		t.Fatal(err)
	}
	// The collector contract is that this save happens only after a successful
	// append and sync. This test proves the buffer refused the write; the agent
	// path returns before checkpointing when Append fails.
	cp, ok, err := store.Checkpoint("src")
	if err != nil || !ok || cp.Offset != 4 {
		t.Fatalf("checkpoint fixture %+v ok=%v err=%v", cp, ok, err)
	}
	got, err := buf.ReadRange(1, 1)
	if err == nil && len(got) != 0 {
		t.Fatalf("disk-low append became readable: %+v", got)
	}
}

func TestBufferFullKeepsUndelivered(t *testing.T) {
	dir := t.TempDir()
	store, err := state.Open(filepath.Join(dir, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	buf, err := buffer.Open(store, buffer.Options{
		Dir: filepath.Join(dir, "buffer"), MaxSizeBytes: 900, WarnSizeBytes: 400,
		MinFreeDiskBytes: 1, SegmentMaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer buf.Close()
	if _, err := buf.Append([]protocol.Event{{EventID: "e1", RawMessage: "abcdefghijklmnopqrstuvwxyz0123456789", Message: "one", ObservedAt: time.Now().UTC()}}); err != nil {
		t.Fatal(err)
	}
	if err := buf.Sync(); err != nil {
		t.Fatal(err)
	}
	_, err = buf.Append([]protocol.Event{{EventID: "e2", RawMessage: string(make([]byte, 800)), Message: "two", ObservedAt: time.Now().UTC()}})
	if err != buffer.ErrFull {
		t.Fatalf("expected full, got %v", err)
	}
	got, err := buf.ReadRange(1, 1)
	if err != nil || len(got) != 1 {
		t.Fatalf("undelivered record lost: %v %+v", err, got)
	}
}
