package buffer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

func TestCorruptSegmentIsNotSkipped(t *testing.T) {
	dir := t.TempDir()
	store, err := state.Open(filepath.Join(dir, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	opts := Options{
		Dir: filepath.Join(dir, "buffer"), MaxSizeBytes: 8 << 20, WarnSizeBytes: 4 << 20,
		MinFreeDiskBytes: 1, SegmentMaxBytes: 400,
	}
	buf, err := Open(store, opts)
	if err != nil {
		t.Fatal(err)
	}
	var seqs []uint64
	for i := 0; i < 12; i++ {
		evs, err := buf.Append([]protocol.Event{sample("record-" + string(rune('a'+i)) + "-payload-that-forces-segment-rotation")})
		if err != nil {
			t.Fatal(err)
		}
		seqs = append(seqs, evs[0].Sequence)
		if err := buf.Sync(); err != nil {
			t.Fatal(err)
		}
	}
	if err := buf.Close(); err != nil {
		t.Fatal(err)
	}
	segs, err := store.ListSegments()
	if err != nil || len(segs) < 3 {
		t.Fatalf("expected multiple segments, got %d err=%v", len(segs), err)
	}
	victim := segs[1]
	raw, err := os.ReadFile(victim.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < headerSize+16 {
		t.Fatal("segment too small to corrupt")
	}
	raw[headerSize+12] ^= 0xff
	if err := os.WriteFile(victim.Path, raw, 0o640); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(store, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if !reopened.Corrupt() {
		t.Fatal("corrupt segment was not detected")
	}
	if _, err := reopened.ReadRange(1, seqs[len(seqs)-1]); err == nil {
		t.Fatal("corrupt range was readable")
	}
	if err := reopened.MarkDelivered(seqs[len(seqs)-1]); err == nil {
		t.Fatal("delivered_through advanced across a corrupt segment")
	}
	delivered, err := store.DeliveredThrough()
	if err != nil {
		t.Fatal(err)
	}
	if delivered != 0 {
		t.Fatalf("delivered_through = %d", delivered)
	}
	if _, err := os.Stat(victim.Path); err != nil {
		t.Fatal("corrupt segment was not preserved")
	}
}
