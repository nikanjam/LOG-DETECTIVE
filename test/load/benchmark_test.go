package load

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/buffer"
	filecol "github.com/nikanjam/LOG-DETECTIVE/internal/collectors/file"
	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

func BenchmarkFileReadAndBuffer(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "app.log")
	f, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < b.N; i++ {
		if _, err := fmt.Fprintf(f, "bench-event-%d payload\n", i); err != nil {
			b.Fatal(err)
		}
	}
	_ = f.Close()
	store, err := state.Open(filepath.Join(dir, "agent.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	buf, err := buffer.Open(store, buffer.Options{
		Dir: filepath.Join(dir, "buffer"), MaxSizeBytes: 512 << 20, WarnSizeBytes: 384 << 20,
		MinFreeDiskBytes: 1, SegmentMaxBytes: 64 << 20,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer buf.Close()
	reader := filecol.NewManager(filecol.Source{ID: "src", Path: path, Service: "bench"}, filecol.Options{
		MaxRecordBytes: 1 << 20, ReadBufferBytes: 64 << 10, MaxReadBytesPerCycle: 1 << 20,
		TailFromEndMinBytes: 1 << 30, Hostname: "host", BootID: "boot", AgentID: "agent",
	})
	defer reader.Close()
	b.ResetTimer()
	start := time.Now()
	var events int
	for {
		res, err := reader.ReadAvailable()
		if err != nil {
			b.Fatal(err)
		}
		if len(res.Events) == 0 {
			break
		}
		if _, err := buf.Append(res.Events); err != nil {
			b.Fatal(err)
		}
		events += len(res.Events)
	}
	if err := buf.Sync(); err != nil {
		b.Fatal(err)
	}
	elapsed := time.Since(start)
	b.ReportMetric(float64(events)/elapsed.Seconds(), "events/s")
	_ = protocol.SchemaVersion
}
