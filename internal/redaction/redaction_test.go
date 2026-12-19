package redaction

import (
	"strings"
	"testing"
)

func TestRedactsSecrets(t *testing.T) {
	r := New()
	cases := []string{
		"Authorization: Bearer abc.def.ghi",
		"password=super-secret",
		"api_key=abcd1234",
		"access_token=tok_live_123",
		"session_id=xyz",
		"Cookie: sid=abc; theme=dark",
		"dsn=postgres://app:s3cret@db/app",
	}
	for _, in := range cases {
		out, changed := r.Apply(in)
		if !changed {
			t.Fatalf("expected redaction for %q", in)
		}
		if strings.Contains(out, "super-secret") || strings.Contains(out, "s3cret") || strings.Contains(out, "abc.def.ghi") || strings.Contains(out, "tok_live_123") {
			t.Fatalf("secret survived: %q -> %q", in, out)
		}
	}
}

func TestLeavesOrdinaryLog(t *testing.T) {
	r := New()
	in := `nginx error: upstream timed out while reading response header from upstream`
	out, changed := r.Apply(in)
	if changed || out != in {
		t.Fatalf("ordinary log was changed: %q", out)
	}
}
