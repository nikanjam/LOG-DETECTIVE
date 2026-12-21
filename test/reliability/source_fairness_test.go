package reliability

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHotSourceDoesNotStarveQuietSources(t *testing.T) {
	dir := t.TempDir()
	hot := filepath.Join(dir, "hot.log")
	if err := os.WriteFile(hot, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var paths []string
	paths = append(paths, hot)
	for i := 0; i < 6; i++ {
		p := filepath.Join(dir, fmt.Sprintf("quiet-%d.log", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("quiet-%d\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	backend, ca := startBackend(t, dir)
	cfg := testConfig(t, dir, hot, backend.URL, ca)
	cfg.Collection.ManualPaths = paths
	cfg.Collection.MaxReadBytesPerCycle = 4096
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := runAgent(ctx, cfg)

	stop := make(chan struct{})
	go func() {
		n := 0
		for {
			select {
			case <-stop:
				return
			default:
				f, err := os.OpenFile(hot, os.O_APPEND|os.O_WRONLY, 0o644)
				if err != nil {
					return
				}
				for i := 0; i < 50; i++ {
					_, _ = fmt.Fprintf(f, "evt-%06d\n", n+i)
				}
				_ = f.Close()
				n += 50
				time.Sleep(20 * time.Millisecond)
			}
		}
	}()
	waitCount(t, backend, 6, 8*time.Second)
	close(stop)
	cancel()
	<-done
}
