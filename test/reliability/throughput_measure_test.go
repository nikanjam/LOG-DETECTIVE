package reliability

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMeasureBurstThroughput(t *testing.T) {
	if os.Getenv("LOGDETECTIVE_MEASURE") != "1" {
		t.Skip("set LOGDETECTIVE_MEASURE=1 to record throughput")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	backend, ca := startBackend(t, dir)
	cfg := testConfig(t, dir, path, backend.URL, ca)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAgent(ctx, cfg)
	time.Sleep(400 * time.Millisecond)

	const total = 20000
	start := time.Now()
	appendLines(t, path, 0, total)
	writeElapsed := time.Since(start)
	waitCount(t, backend, total, 30*time.Second)
	deliverElapsed := time.Since(start)
	cancel()
	<-done
	t.Logf("generated=%d unique=%d write_duration=%s until_delivered=%s write_eps=%.0f delivered_eps=%.0f",
		total, backend.EventCount(), writeElapsed, deliverElapsed,
		float64(total)/writeElapsed.Seconds(), float64(backend.EventCount())/deliverElapsed.Seconds())
	if backend.EventCount() != total {
		t.Fatalf("unique=%d generated=%d", backend.EventCount(), total)
	}
	line := fmt.Sprintf("MEASURE generated=%d unique=%d write=%s delivered=%s write_eps=%.0f delivered_eps=%.0f\n",
		total, backend.EventCount(), writeElapsed, deliverElapsed,
		float64(total)/writeElapsed.Seconds(), float64(backend.EventCount())/deliverElapsed.Seconds())
	_ = os.WriteFile("/tmp/logdetective-measure.txt", []byte(line), 0o644)
}
