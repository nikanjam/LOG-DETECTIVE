package file

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

func TestRotationDrainsBeyondOneCycle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	var body []byte
	for i := 0; i < 40; i++ {
		body = append(body, []byte(fmt.Sprintf("old-%02d\n", i))...)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	o := opts()
	o.MaxReadBytesPerCycle = 32
	o.ReadBufferBytes = 16
	m := NewManager(Source{ID: "src", Path: path, Service: "app"}, o)
	defer m.Close()
	res, err := m.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) == 0 || len(res.Events) >= 40 {
		t.Fatalf("first cycle should be partial, got %d", len(res.Events))
	}
	if err := os.Rename(path, filepath.Join(dir, "app.log.1")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("new-line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := messages(res.Events)
	for i := 0; i < 30; i++ {
		res, err = m.ReadAvailable()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, messages(res.Events)...)
	}
	for i := 0; i < 40; i++ {
		want := fmt.Sprintf("old-%02d", i)
		if !contains(got, want) {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
	if !contains(got, "new-line") {
		t.Fatalf("new generation was not read: %v", got)
	}
}

func TestMultipleRotationsKeepDraining(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("g1-a\ng1-b\ng1-c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := opts()
	o.MaxReadBytesPerCycle = 8
	o.ReadBufferBytes = 8
	m := NewManager(Source{ID: "src", Path: path, Service: "app"}, o)
	defer m.Close()
	first, err := m.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	got := messages(first.Events)
	if err := os.Rename(path, filepath.Join(dir, "app.log.1")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("g2-a\ng2-b\ng2-c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := m.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, messages(second.Events)...)
	if err := os.Rename(path, filepath.Join(dir, "app.log.2")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("g3-a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		res, err := m.ReadAvailable()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, messages(res.Events)...)
	}
	for _, want := range []string{"g1-a", "g1-b", "g1-c", "g2-a", "g2-b", "g2-c", "g3-a"} {
		if !contains(got, want) {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
}

func TestRestartWhileDraining(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("keep-1\nkeep-2\nkeep-3\nkeep-4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := opts()
	o.MaxReadBytesPerCycle = 8
	o.ReadBufferBytes = 8
	m := NewManager(Source{ID: "src", Path: path, Service: "app"}, o)
	res, err := m.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	got := messages(res.Events)
	if err := os.Rename(path, filepath.Join(dir, "app.log.1")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fresh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = m.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, messages(res.Events)...)
	cps := append([]state.Checkpoint{}, res.Checkpoints...)
	_ = m.Close()

	m2 := NewManager(Source{ID: "src", Path: path, Service: "app"}, o)
	defer m2.Close()
	m2.Restore(cps)
	for i := 0; i < 20; i++ {
		res, err = m2.ReadAvailable()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, messages(res.Events)...)
	}
	for _, want := range []string{"keep-1", "keep-2", "keep-3", "keep-4", "fresh"} {
		if !contains(got, want) {
			t.Fatalf("restart lost %s in %v checkpoints=%+v", want, got, cps)
		}
	}
}

func TestOpenFailureKeepsOldEvents(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("old-event\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(Source{ID: "src", Path: path, Service: "app"}, opts())
	defer m.Close()
	if _, err := m.ReadAvailable(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(dir, "app.log.1")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "app.log.1"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("still-old\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	// New generation exists but is not readable.
	if err := os.WriteFile(path, []byte("secret\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	res, err := m.ReadAvailable()
	if err == nil {
		t.Fatal("expected open failure for unreadable replacement")
	}
	if !contains(messages(res.Events), "still-old") {
		t.Fatalf("old generation events discarded: %v err=%v", messages(res.Events), err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = m.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if !contains(messages(res.Events), "secret") {
		t.Fatalf("retry did not resume: %v", messages(res.Events))
	}
}

func TestDrainedGenerationCloses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := NewManager(Source{ID: "src", Path: path, Service: "app"}, opts())
	defer m.Close()
	if _, err := m.ReadAvailable(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, filepath.Join(dir, "app.log.1")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("next\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err := m.ReadAvailable(); err != nil {
			t.Fatal(err)
		}
	}
	if m.DrainingCount() != 0 {
		t.Fatalf("draining generations remained: %d", m.DrainingCount())
	}
	if err := os.Remove(filepath.Join(dir, "app.log.1")); err != nil {
		t.Fatal(err)
	}
}
