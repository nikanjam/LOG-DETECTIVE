package reliability

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/agent"
	"github.com/nikanjam/LOG-DETECTIVE/internal/logging"
)

func TestCrashRecoveryDoesNotSkipDurableRecords(t *testing.T) {
	if os.Getenv("LOGDETECTIVE_CRASH_CHILD") == "1" {
		runCrashChild()
		return
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	backend, ca := startBackend(t, dir)
	cfg := testConfig(t, dir, path, backend.URL, ca)
	cfgPath := filepath.Join(dir, "agent.yaml")
	writeConfig(t, cfgPath, cfg)

	cmd := exec.Command(os.Args[0], "-test.run=TestCrashRecoveryDoesNotSkipDurableRecords", "-test.v")
	cmd.Env = append(os.Environ(),
		"LOGDETECTIVE_CRASH_CHILD=1",
		"LOGDETECTIVE_CRASH_CONFIG="+cfgPath,
	)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	appendLines(t, path, 0, 30)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) && backend.EventCount() < 30 {
		time.Sleep(100 * time.Millisecond)
	}
	if backend.EventCount() < 30 {
		_ = cmd.Process.Kill()
		t.Fatalf("child did not deliver before crash: %d", backend.EventCount())
	}
	appendLines(t, path, 30, 20)
	time.Sleep(400 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_, _ = cmd.Process.Wait()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAgent(ctx, cfg)
	waitCount(t, backend, 50, 10*time.Second)
	cancel()
	<-done
	if backend.EventCount() != 50 {
		t.Fatalf("unique events after crash = %d", backend.EventCount())
	}
}

func runCrashChild() {
	cfgPath := os.Getenv("LOGDETECTIVE_CRASH_CONFIG")
	cfg, err := loadCrashConfig(cfgPath)
	if err != nil {
		os.Exit(2)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = agent.Run(ctx, cfg, logging.New("error"))
}
