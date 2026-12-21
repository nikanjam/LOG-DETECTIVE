package nginx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCommentsQuotesAndEscapes(t *testing.T) {
	src := `
# access_log /tmp/from-comment.log;
error_log /var/log/nginx/error.log;
http {
  access_log "/var/log/nginx/quoted access.log";
  access_log '/var/log/nginx/single.log';
  # server { access_log /tmp/also-comment.log; }
  server {
    access_log /var/log/nginx/escaped\ path.log;
  }
}
`
	refs, err := ParseBytes(src, "nginx.conf", "/etc/nginx")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, ref := range refs {
		if ref.Path != "" {
			got[ref.Path] = true
		}
		if ref.Path == "/tmp/from-comment.log" || ref.Path == "/tmp/also-comment.log" {
			t.Fatalf("comment became a log destination: %+v", refs)
		}
	}
	for _, want := range []string{
		"/var/log/nginx/error.log",
		"/var/log/nginx/quoted access.log",
		"/var/log/nginx/single.log",
		"/var/log/nginx/escaped path.log",
	} {
		if !got[want] {
			t.Fatalf("missing %s in %+v", want, refs)
		}
	}
}

func TestRelativePathsAndUnsupported(t *testing.T) {
	src := "error_log stderr;\nhttp {\n access_log logs/access.log;\n access_log syslog:server=127.0.0.1;\n access_log /var/log/nginx/$host.log;\n}\n"
	refs, err := ParseBytes(src, "nginx.conf", "/etc/nginx")
	if err != nil {
		t.Fatal(err)
	}
	var relative, syslog, variable, stderr bool
	for _, ref := range refs {
		if ref.Path == "/etc/nginx/logs/access.log" {
			relative = true
		}
		if ref.Unsupported == "syslog" {
			syslog = true
		}
		if ref.Unsupported == "variable_path" {
			variable = true
		}
		if ref.Unsupported == "non_file" {
			stderr = true
		}
	}
	if !relative || !syslog || !variable || !stderr {
		t.Fatalf("refs=%+v", refs)
	}
}

func TestMissingAndCircularIncludes(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "nginx.conf")
	other := filepath.Join(dir, "other.conf")
	if err := os.WriteFile(other, []byte("include "+main+";\naccess_log "+filepath.Join(dir, "a.log")+";\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := "include " + other + ";\ninclude " + filepath.Join(dir, "missing.conf") + ";\n"
	if err := os.WriteFile(main, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	refs, err := ParseFile(main)
	if err != nil {
		t.Fatal(err)
	}
	foundLog, missing := false, false
	for _, ref := range refs {
		if ref.Path == filepath.Join(dir, "a.log") {
			foundLog = true
		}
		if ref.Unsupported == "missing_include" {
			missing = true
		}
	}
	if !foundLog || !missing {
		t.Fatalf("refs=%+v", refs)
	}
}
