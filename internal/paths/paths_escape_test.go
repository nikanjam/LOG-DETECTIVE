package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSymlinkEscapeRejectedOnOpen(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.log")
	if err := os.WriteFile(secret, []byte("nope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "escape.log")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenAllowed(link, []string{root}); err == nil {
		t.Fatal("symlink escape was opened")
	}
	ok := filepath.Join(root, "app.log")
	if err := os.WriteFile(ok, []byte("yes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := OpenAllowed(ok, []string{root})
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
}
