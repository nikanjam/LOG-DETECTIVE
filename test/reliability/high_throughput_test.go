package reliability

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestHighThroughputAccounting(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	for _, rate := range []int{1000, 5000, 10000} {
		t.Run(fmt.Sprintf("%d_eps", rate), func(t *testing.T) {
			runRate(t, rate, 2)
		})
	}
}

func runRate(t *testing.T, rate, sources int) {
	dir := t.TempDir()
	paths := make([]string, sources)
	for i := 0; i < sources; i++ {
		paths[i] = filepath.Join(dir, fmt.Sprintf("src-%d.log", i))
		if err := os.WriteFile(paths[i], nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	backend, ca := startBackend(t, dir)
	cfg := testConfig(t, dir, paths[0], backend.URL, ca)
	cfg.Collection.ManualPaths = paths
	cfg.Collection.MaxConcurrentSources = sources
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAgent(ctx, cfg)
	time.Sleep(400 * time.Millisecond)

	duration := 1500 * time.Millisecond
	perSource := rate / sources
	var wg sync.WaitGroup
	generated := make([]int, sources)
	start := time.Now()
	for i := 0; i < sources; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			f, err := os.OpenFile(paths[i], os.O_APPEND|os.O_WRONLY, 0o644)
			if err != nil {
				t.Errorf("open: %v", err)
				return
			}
			defer f.Close()
			interval := time.Second / time.Duration(perSource)
			n := 0
			for time.Since(start) < duration {
				if _, err := fmt.Fprintf(f, "src-%d-evt-%06d\n", i, n); err != nil {
					t.Errorf("write: %v", err)
					return
				}
				n++
				time.Sleep(interval)
			}
			generated[i] = n
		}(i)
	}
	wg.Wait()
	total := 0
	for _, n := range generated {
		total += n
	}
	waitCount(t, backend, total, 20*time.Second)
	cancel()
	<-done
	if backend.EventCount() != total {
		t.Fatalf("rate %d: backend unique %d generated %d", rate, backend.EventCount(), total)
	}
}
