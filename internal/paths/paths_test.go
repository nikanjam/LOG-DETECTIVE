package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRejectEscapeAndAllowChild(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "app.log")
	if err := os.WriteFile(child, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveAllowed(child, []string{root}); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveAllowed("/etc/passwd", []string{root}); err == nil {
		t.Fatal("expected escape rejection")
	}
}
