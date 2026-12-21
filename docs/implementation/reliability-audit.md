# Agent Reliability Audit

Date: 2026-12-21  
Branch: `feature/agent-mvp`  
Baseline commit before this phase: `54bb096cb3ce71a286555aa0913914b78765e7ed`

This audit covers the Agent only. It does not start the central backend.

| Issue | Severity | Root cause | Fix | Regression test | Result |
|---|---|---|---|---|---|
| Rotation closed the old descriptor after one read cycle | Critical | `Reader` owned one descriptor and treated rotation as an immediate switch | `Manager` keeps draining generations open across cycles and persists per-generation checkpoints | `TestRotationDrainsBeyondOneCycle`, `TestRotationUnderLoadExactAccounting` | Passed |
| Multiple rotations between reconcile cycles | Critical | Only the open descriptor and the current path were followed | Rotated siblings `name.*` and `name-*` in the same directory are attached as draining generations; drained identities are remembered | `TestMultipleRotationsKeepDraining`, `TestRotationUnderLoadExactAccounting` | Passed |
| Read errors discarded already collected events | Critical | Agent continued to the next source when `ReadAvailable` returned an error | Events are persisted even when a later open fails; the source stays degraded and retries | `TestOpenFailureKeepsOldEvents` | Passed |
| Oversized records broke framing | Critical | Framer emitted a truncated fragment before the newline and resumed mid-record | Retain at most `MaxRecordBytes`, discard until newline, emit one truncated record, reread incomplete records from the last durable boundary | `internal/framing/framing_test.go` | Passed |
| Corrupt buffer segments were skipped | Critical | `ReadRange` ignored `corrupt` segments and recovery truncated middle CRC failures as a torn tail | Delivery stops on corrupt, missing, or gapped sequences; corrupt files are preserved; `delivered_through` does not advance | `TestCorruptSegmentIsNotSkipped` | Passed |
| Checkpoint could advance after a failed buffer write | Critical | An empty later read saved the in-memory offset after append had failed | Checkpoints advance only after append and sync succeed | `TestAgentDoesNotCheckpointWhenDiskIsLow` | Passed |
| Nginx `#` comments became tokens | High | Comment state reused the quote flag | Comments are skipped until newline; quoted `#` is preserved | `TestCommentsQuotesAndEscapes` | Passed |
| Journal timestamps used `time.Now()` | High | Native reader ignored `sd_journal_get_realtime_usec` | Source timestamp comes from the journal realtime clock; observed time stays separate | `TestNativeJournalRealtimeAndCursor` | Passed on this systemd host |
| Journal tail seek did not observe new entries | High | `sd_journal_seek_tail` leaves the cursor after the last entry | Tail seek is followed by `previous` so later `next` calls see new entries | `TestNativeJournalRealtimeAndCursor` | Passed |
| Shutdown could close storage while loops were running | High | `Run` returned on context cancel without waiting for goroutines | Shared cancellation, wait with a 15s deadline, then close buffer and SQLite | integration and reliability agent runs | Passed |
| Health marked every reader active | High | Health used reader existence, not source state | Health reports discovered, active, draining, permission, missing, degraded, and buffer states | reliability runs and health snapshot fields | Implemented; health JSON is exercised indirectly |
| Inotify poll read one buffer and ignored overflow recovery beyond a log line | Medium | Poll did not drain until `EAGAIN`; watches were not removed | Poll drains the queue; overflow forces the normal reconcile read; stale watches are removed | `TestWatchIsIdempotentAndSeesCreate` | Passed for watch setup; overflow is handled by the reconcile path |
| Path allow checks were not descriptor-based | High | Symlink resolution happened before a later `os.Open` | `OpenAllowed` rechecks `/proc/self/fd` and requires a regular file | `TestSymlinkEscapeRejectedOnOpen` | Passed |
| Delivery rescanned whole segments | High | `ReadRange` and ACK verification reread every record in a segment | Segment offsets are indexed and reads seek to the requested sequence | `TestMeasureBurstThroughput` | Passed; see load results |

## Checkpoint ordering

The Agent persists events, fsyncs the buffer, and only then saves generation checkpoints. A failed append leaves the previous checkpoint in place. Restart rereads from the last durable record boundary.

## What this audit does not claim

Passing these tests is not a proof of zero loss. `copytruncate`, deletion before the Agent opens a file, and a source deleted after the last descriptor is closed remain loss windows. Those cases are documented in [known-limitations.md](known-limitations.md).
