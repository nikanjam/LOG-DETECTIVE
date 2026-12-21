package fileid

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFingerprintUsesOpenedDescriptor(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, []byte("first-line\nsecond\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	id, err := FromFile(path, f)
	if err != nil {
		t.Fatal(err)
	}
	if id.Inode == 0 || id.Fingerprint == "" {
		t.Fatalf("identity %+v", id)
	}
	if err := os.Rename(path, filepath.Join(dir, "app.log.1")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := FingerprintFile(f, id.Size)
	if err != nil {
		t.Fatal(err)
	}
	if again != id.Fingerprint {
		t.Fatal("fingerprint changed after path replacement")
	}
}
