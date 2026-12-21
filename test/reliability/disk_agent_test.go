package reliability

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

func TestAgentDoesNotCheckpointWhenDiskIsLow(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("must-not-checkpoint\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	backend, ca := startBackend(t, dir)
	cfg := testConfig(t, dir, path, backend.URL, ca)
	cfg.Buffer.MinFreeDiskBytes = 1 << 62
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := runAgent(ctx, cfg)
	<-done
	if backend.EventCount() != 0 {
		t.Fatalf("events delivered despite disk pressure: %d", backend.EventCount())
	}
	store, err := state.Open(filepath.Join(cfg.Agent.DataDir, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sources, err := store.ListSources()
	if err != nil {
		t.Fatal(err)
	}
	for _, src := range sources {
		cp, ok, err := store.Checkpoint(src.ID)
		if err != nil {
			t.Fatal(err)
		}
		if ok && cp.Offset > 0 {
			t.Fatalf("checkpoint advanced to %d while disk writes were refused", cp.Offset)
		}
	}
}
