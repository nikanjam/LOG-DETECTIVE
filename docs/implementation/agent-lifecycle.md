# Agent Lifecycle

## Concurrency

`Run` starts three loops under one cancellable context:

- collection
- sending
- periodic buffer sync

A health listener runs beside them. Failure of a loop or of the health listener cancels the shared context.

## Shutdown

1. Cancel the shared context.
2. Wait up to 15 seconds for the loops to exit.
3. Flush complete file records that can still be read.
4. Attempt remaining sends until the buffer is empty or the deadline expires.
5. Sync and close the buffer, then close SQLite.

Storage is closed only after the loops have been asked to stop and the wait finishes or times out. A timeout is returned as a shutdown error.

SIGKILL does not run this path. Recovery then depends on durable segments and the last saved checkpoint.

## Source isolation

A read error on one source does not discard events already returned by that source, and does not stop reads of other sources. Buffer-full and disk-low pause collection without deleting undelivered segments.

## Health

Health is derived from source state, buffer state, and send results. A source that has only been discovered is not counted as active. Journal unavailability, buffer corruption, and send failure keep the Agent degraded. A successful send does not clear an unrelated degradation.
