package nginx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseIncludesAndVhosts(t *testing.T) {
	dir := t.TempDir()
	confd := filepath.Join(dir, "conf.d")
	if err := os.Mkdir(confd, 0o755); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(dir, "nginx.conf")
	include := filepath.Join(confd, "site.conf")
	if err := os.WriteFile(include, []byte("server {\n  access_log "+filepath.Join(dir, "site-access.log")+";\n  error_log "+filepath.Join(dir, "site-error.log")+";\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := "error_log " + filepath.Join(dir, "main-error.log") + ";\nhttp {\n  include " + filepath.Join(confd, "*.conf") + ";\n  access_log off;\n  server {\n    access_log " + filepath.Join(dir, "vhost-access.log") + " combined;\n    location /x { access_log off; }\n  }\n  server {\n    access_log syslog:server=unix:/dev/log;\n  }\n}\n"
	if err := os.WriteFile(main, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	refs, err := ParseFile(main)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	syslog := false
	for _, ref := range refs {
		if ref.Unsupported == "syslog" {
			syslog = true
		}
		if ref.Path != "" {
			got[ref.Path] = true
		}
	}
	for _, want := range []string{
		filepath.Join(dir, "main-error.log"),
		filepath.Join(dir, "site-access.log"),
		filepath.Join(dir, "site-error.log"),
		filepath.Join(dir, "vhost-access.log"),
	} {
		if !got[want] {
			t.Fatalf("missing %s in %+v", want, refs)
		}
	}
	if !syslog {
		t.Fatal("syslog destination was not recorded")
	}
}
