package reliability

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSustainedTenThousandPerSecond(t *testing.T) {
	if os.Getenv("LOGDETECTIVE_MEASURE") != "1" {
		t.Skip("set LOGDETECTIVE_MEASURE=1 to record sustained rate")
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

	const rate = 10000
	const seconds = 3
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	written := 0
	for written < rate*seconds {
		batchStart := time.Now()
		for i := 0; i < 100; i++ {
			if _, err := fmt.Fprintf(f, "evt-%06d\n", written); err != nil {
				t.Fatal(err)
			}
			written++
		}
		target := time.Duration(written) * time.Second / rate
		if sleep := target - time.Since(start); sleep > 0 {
			time.Sleep(sleep)
		}
		_ = batchStart
	}
	_ = f.Close()
	genElapsed := time.Since(start)
	waitCount(t, backend, written, 20*time.Second)
	deliverElapsed := time.Since(start)
	cancel()
	<-done
	line := fmt.Sprintf("SUSTAINED generated=%d unique=%d gen_duration=%s gen_eps=%.0f until_delivered=%s delivered_eps=%.0f\n",
		written, backend.EventCount(), genElapsed, float64(written)/genElapsed.Seconds(), deliverElapsed, float64(backend.EventCount())/deliverElapsed.Seconds())
	_ = os.WriteFile("/tmp/logdetective-sustained.txt", []byte(line), 0o644)
	if backend.EventCount() != written {
		t.Fatalf("unique=%d generated=%d", backend.EventCount(), written)
	}
	if float64(written)/genElapsed.Seconds() < 9000 {
		t.Fatalf("generator did not sustain the target rate: %.0f eps", float64(written)/genElapsed.Seconds())
	}
}
