package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/agent"
	"github.com/nikanjam/LOG-DETECTIVE/internal/config"
	"github.com/nikanjam/LOG-DETECTIVE/internal/fakebackend"
	"github.com/nikanjam/LOG-DETECTIVE/internal/logging"
)

func TestAgentCollectsManualFileAndSends(t *testing.T) {
	backend, err := fakebackend.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	if err := os.WriteFile(logPath, []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, backend.CACert, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Agent.DataDir = filepath.Join(dir, "data")
	cfg.Collection.AllowRoots = []string{dir}
	cfg.Collection.ManualPaths = []string{logPath}
	cfg.Collection.NginxConfig = filepath.Join(dir, "missing-nginx.conf")
	cfg.Collection.JournalEnabled = false
	cfg.Collection.DiscoveryInterval = time.Second
	cfg.Collection.ReconcileInterval = 200 * time.Millisecond
	cfg.Collection.TailFromEndMinBytes = 1 << 30
	cfg.Sender.Endpoint = backend.URL
	cfg.Sender.CAFile = ca
	cfg.Sender.FlushInterval = 100 * time.Millisecond
	cfg.Health.Listen = "127.0.0.1:0"
	cfg.Buffer.MinFreeDiskBytes = 1
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx, cfg, logging.New("error")) }()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if backend.EventCount() >= 2 {
			cancel()
			<-done
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
	<-done
	t.Fatalf("expected collected events, got %d", backend.EventCount())
}
