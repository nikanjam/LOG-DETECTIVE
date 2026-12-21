package reliability

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/agent"
	"github.com/nikanjam/LOG-DETECTIVE/internal/config"
	"github.com/nikanjam/LOG-DETECTIVE/internal/fakebackend"
	"github.com/nikanjam/LOG-DETECTIVE/internal/logging"
)

func testConfig(t *testing.T, dir, logPath, backendURL, ca string) config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.Agent.DataDir = filepath.Join(dir, "data")
	cfg.Collection.AllowRoots = []string{dir}
	cfg.Collection.ManualPaths = []string{logPath}
	cfg.Collection.NginxConfig = filepath.Join(dir, "missing-nginx.conf")
	cfg.Collection.JournalEnabled = false
	cfg.Collection.DiscoveryInterval = time.Second
	cfg.Collection.ReconcileInterval = 200 * time.Millisecond
	cfg.Collection.TailFromEndMinBytes = 1 << 30
	cfg.Collection.MaxReadBytesPerCycle = 1 << 20
	cfg.Sender.Endpoint = backendURL
	cfg.Sender.CAFile = ca
	cfg.Sender.FlushInterval = 100 * time.Millisecond
	cfg.Sender.RetryMaxInterval = time.Second
	cfg.Health.Listen = "127.0.0.1:0"
	cfg.Buffer.MinFreeDiskBytes = 1
	cfg.Buffer.MaxSizeBytes = 64 << 20
	cfg.Buffer.WarnSizeBytes = 48 << 20
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func startBackend(t *testing.T, dir string) (*fakebackend.Server, string) {
	t.Helper()
	backend, err := fakebackend.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backend.Close() })
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, backend.CACert, 0o600); err != nil {
		t.Fatal(err)
	}
	return backend, ca
}

func runAgent(ctx context.Context, cfg config.Config) <-chan error {
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx, cfg, logging.New("error")) }()
	return done
}

func appendLines(t *testing.T, path string, start, n int) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for i := 0; i < n; i++ {
		if _, err := fmt.Fprintf(f, "evt-%06d\n", start+i); err != nil {
			t.Fatal(err)
		}
	}
}

func waitCount(t *testing.T, backend *fakebackend.Server, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if backend.EventCount() >= want {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("backend has %d events, want %d", backend.EventCount(), want)
}
