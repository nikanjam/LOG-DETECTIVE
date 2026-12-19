package sender

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nikanjam/LOG-DETECTIVE/internal/buffer"
	"github.com/nikanjam/LOG-DETECTIVE/internal/fakebackend"
	"github.com/nikanjam/LOG-DETECTIVE/internal/protocol"
	"github.com/nikanjam/LOG-DETECTIVE/internal/state"
)

func TestSendRetryAndAck(t *testing.T) {
	backend, err := fakebackend.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, backend.CACert, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(filepath.Join(dir, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	buf, err := buffer.Open(store, buffer.Options{
		Dir: filepath.Join(dir, "buffer"), MaxSizeBytes: 8 << 20, WarnSizeBytes: 4 << 20,
		MinFreeDiskBytes: 1, SegmentMaxBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer buf.Close()
	ev := protocol.Event{EventID: "e1", RawMessage: "hello", Message: "hello", ObservedAt: time.Now().UTC()}
	if _, err := buf.Append([]protocol.Event{ev}); err != nil {
		t.Fatal(err)
	}
	if err := buf.Sync(); err != nil {
		t.Fatal(err)
	}
	snd, err := New(buf, store, Options{
		Endpoint: backend.URL, BatchSize: 10, Timeout: 5 * time.Second, RetryMaxInterval: time.Second,
		CAFile: ca, AgentID: "agent",
	})
	if err != nil {
		t.Fatal(err)
	}
	backend.FailNext(1)
	if _, err := snd.SendOnce(context.Background()); err == nil {
		t.Fatal("expected first send to fail")
	}
	n, err := snd.SendOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || backend.EventCount() != 1 {
		t.Fatalf("sent=%d stored=%d", n, backend.EventCount())
	}
	stats, _ := buf.Stats()
	if stats.DeliveredSeq != 1 {
		t.Fatalf("delivered=%d", stats.DeliveredSeq)
	}
}
