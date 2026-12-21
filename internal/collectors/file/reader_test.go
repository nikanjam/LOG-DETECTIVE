package file

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
)

func opts() Options {
	return Options{
		MaxRecordBytes: 1024, ReadBufferBytes: 4096, MaxReadBytesPerCycle: 1 << 20,
		TailFromEndMinBytes: 1 << 30, Hostname: "host", BootID: "boot", AgentID: "agent",
	}
}

func TestIncrementalAndPartial(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("one\npart"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewReader(Source{ID: "src", Path: path, Service: "app"}, opts())
	defer r.Close()
	res, err := r.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 || res.Events[0].RawMessage != "one" {
		t.Fatalf("got %+v", res.Events)
	}
	if res.Checkpoint.Offset != 4 {
		t.Fatalf("checkpoint offset = %d", res.Checkpoint.Offset)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("ial\ntwo\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	res, err = r.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 2 || res.Events[0].RawMessage != "partial" || res.Events[1].RawMessage != "two" {
		t.Fatalf("got %+v", messages(res.Events))
	}
}

func TestRenameKeepsOpenDescriptor(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("before\n"); err != nil {
		t.Fatal(err)
	}
	m := NewManager(Source{ID: "src", Path: path, Service: "app"}, opts())
	defer m.Close()
	res, err := m.ReadAvailable()
	if err != nil || len(res.Events) != 1 {
		t.Fatalf("initial read: %v %+v", err, res.Events)
	}
	if err := os.Rename(path, filepath.Join(dir, "app.log.1")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("after-rename\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("new-file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	var got []string
	for i := 0; i < 8; i++ {
		res, err = m.ReadAvailable()
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, messages(res.Events)...)
		if contains(got, "after-rename") && contains(got, "new-file") {
			return
		}
	}
	t.Fatalf("rotation lost records: %v", got)
}

func TestCopyTruncate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("old-line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewReader(Source{ID: "src", Path: path, Service: "app"}, opts())
	defer r.Close()
	if _, err := r.ReadAvailable(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := r.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated {
		t.Fatal("expected truncation detection")
	}
	if len(res.Events) != 1 || res.Events[0].RawMessage != "new" {
		t.Fatalf("got %v", messages(res.Events))
	}
}

func TestRestartFromCheckpoint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewReader(Source{ID: "src", Path: path, Service: "app"}, opts())
	res, err := r.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	cp := res.Checkpoint
	_ = r.Close()
	r2 := NewReader(Source{ID: "src", Path: path, Service: "app"}, opts())
	defer r2.Close()
	r2.Restore(cp)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("three\n")
	_ = f.Close()
	res, err = r2.ReadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 || res.Events[0].RawMessage != "three" {
		t.Fatalf("restart reread history: %v", messages(res.Events))
	}
}

func messages(events []protocol.Event) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = ev.RawMessage
	}
	return out
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}
