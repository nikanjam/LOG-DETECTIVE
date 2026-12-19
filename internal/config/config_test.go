package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestRejectUnknownAndInvalid(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.yaml")
	if err := os.WriteFile(path, []byte("agent:\n  data_dir: /tmp/x\n  log_level: verbose\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected invalid log level to fail")
	}
	if err := os.WriteFile(path, []byte("agent:\n  data_dir: /tmp/x\nunknown: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected unknown field to fail")
	}
}

func TestRejectHTTPEndpoint(t *testing.T) {
	cfg := Default()
	cfg.Sender.Endpoint = "http://127.0.0.1:8080/v1/ingest/batches"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected https requirement")
	}
}
