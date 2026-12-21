package reliability

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRotationUnderLoadExactAccounting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	backend, ca := startBackend(t, dir)
	cfg := testConfig(t, dir, path, backend.URL, ca)
	cfg.Collection.MaxReadBytesPerCycle = 4096
	cfg.Collection.ReadBufferBytes = 4096
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAgent(ctx, cfg)
	time.Sleep(300 * time.Millisecond)

	written := 0
	for rot := 0; rot < 4; rot++ {
		appendLines(t, path, written, 200)
		written += 200
		rotated := filepath.Join(dir, "app.log."+string(rune('1'+rot)))
		if err := os.Rename(path, rotated); err != nil {
			t.Fatal(err)
		}
		appendLines(t, rotated, written, 20)
		written += 20
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	appendLines(t, path, written, 50)
	written += 50
	waitCount(t, backend, written, 15*time.Second)
	cancel()
	<-done
	if backend.EventCount() != written {
		t.Fatalf("unique backend events %d, generated %d", backend.EventCount(), written)
	}
}

func TestCopyTruncateAndRecreate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	backend, ca := startBackend(t, dir)
	cfg := testConfig(t, dir, path, backend.URL, ca)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAgent(ctx, cfg)
	waitCount(t, backend, 1, 5*time.Second)
	if err := os.WriteFile(path, []byte("after-truncate\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitCount(t, backend, 2, 5*time.Second)
	cancel()
	<-done
}
