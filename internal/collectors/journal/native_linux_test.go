//go:build linux && cgo

package journal

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestNativeJournalRealtimeAndCursor(t *testing.T) {
	n := NewNative()
	if err := n.Open(); err != nil {
		t.Fatalf("journal open failed: %v", err)
	}
	defer n.Close()
	if err := n.SeekTail(); err != nil {
		t.Fatal(err)
	}
	msg := "logdetective-journal-probe-" + time.Now().UTC().Format("150405.000000")
	if out, err := exec.Command("logger", "-t", "logdetective", msg).CombinedOutput(); err != nil {
		t.Fatalf("logger failed: %v %s", err, out)
	}
	deadline := time.Now().Add(5 * time.Second)
	var found Entry
	for time.Now().Before(deadline) {
		ok, err := n.Next()
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			_ = n.Wait(200 * time.Millisecond)
			continue
		}
		entry, err := n.Current()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(entry.Message, msg) {
			found = entry
			break
		}
	}
	if found.Cursor == "" {
		t.Fatal("probe journal entry was not observed")
	}
	if found.Realtime.IsZero() {
		t.Fatal("journal realtime timestamp is missing")
	}
	if delta := time.Since(found.Realtime); delta < -time.Minute || delta > time.Minute {
		t.Fatalf("realtime timestamp looks wrong: %s delta=%s", found.Realtime, delta)
	}
	matched, err := n.TestCursor(found.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	if !matched {
		t.Fatal("sd_journal_test_cursor did not match the current entry")
	}
}
