package filewatcher

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchIsIdempotentAndSeesCreate(t *testing.T) {
	dir := t.TempDir()
	w, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.AddDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := w.AddDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app.log"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		events, err := w.Poll()
		if err != nil {
			t.Fatal(err)
		}
		if len(events) > 0 {
			w.ReconcileDirs(nil)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no inotify event observed")
}
