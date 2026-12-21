package reliability

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNetworkOutageBuffersThenDelivers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	backend, ca := startBackend(t, dir)
	backend.FailNext(1_000_000)
	cfg := testConfig(t, dir, path, backend.URL, ca)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAgent(ctx, cfg)

	deadline := time.Now().Add(outageDuration())
	written := 0
	for time.Now().Before(deadline) {
		appendLines(t, path, written, 20)
		written += 20
		time.Sleep(200 * time.Millisecond)
	}
	if backend.EventCount() != 0 {
		t.Fatalf("backend received events during outage: %d", backend.EventCount())
	}
	backend.FailNext(0)
	waitCount(t, backend, written, 30*time.Second)
	cancel()
	<-done
	if backend.EventCount() != written {
		t.Fatalf("after recovery unique=%d generated=%d", backend.EventCount(), written)
	}
}

func outageDuration() time.Duration {
	if os.Getenv("LOGDETECTIVE_SOAK") == "1" {
		return 10 * time.Minute
	}
	return 3 * time.Second
}
