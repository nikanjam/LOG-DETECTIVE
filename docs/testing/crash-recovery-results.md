# Crash Recovery Results

Date: 2026-12-21

## Executed

`TestCrashRecoveryDoesNotSkipDurableRecords` starts a child Agent, waits until 30 events are delivered, appends 20 more events, sends `SIGKILL`, then starts a new Agent on the same data directory.

Result: passed. The backend held 50 unique events after recovery.

## What this proves

- A killed Agent can restart from the same SQLite state and buffer.
- Events already accepted by the fake backend are not required to be absent after restart; uniqueness is counted by event ID.
- The restart did not lose the 50 generated records.

## What this does not prove

The test does not kill the process at every instruction boundary. It does not separately force a crash during segment rotation, ACK processing, or delivered-segment cleanup. Those windows are described in [buffer-integrity.md](../implementation/buffer-integrity.md). Restart after `SIGKILL` remains independent of graceful shutdown.
