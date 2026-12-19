# Failure Scenarios

Status: proposed

This document states expected behavior and the cases where data cannot be recovered. The platform does not claim zero data loss.

## 1. Agent crash or kill

| Moment of crash | Result |
|---|---|
| After read, before buffer fsync | Checkpoint unchanged. Restart re-reads the source. No loss if the source still exists. |
| After buffer fsync, before checkpoint | Restart re-reads and may duplicate. Event IDs match. |
| After checkpoint, before send | Event remains in the buffer and is sent later. |
| After backend ACK, before local delivered mark | Agent resends. Backend returns the stored ACK. |
| After delivered mark | No resend required. |

## 2. Agent restart

Startup loads checkpoints, reconciles file identity, and resumes. A missing file produces a gap record. A replaced file starts a new generation.

## 3. Backend restart

Agents retry. Unacked JetStream messages redeliver to workers. ClickHouse may receive a retry; idempotency before insert prevents most duplicates.

## 4. Network partition

Agents buffer locally. Heartbeats fail and the backend marks agents stale. After recovery, agents drain oldest batches first, subject to a fairness limit so one large backlog does not block heartbeats forever.

## 5. Backend unavailable for 10 minutes

Required test. Collection continues until buffer or disk limits. After recovery, stored events are delivered. The test fails if undelivered events disappear without an explicit gap or quarantine record.

## 6. ClickHouse unavailable

Ingest can still ACK after JetStream persistence. Workers retry. If JetStream reaches `MaxBytes` under `DiscardNew`, ingest returns 503 and agents buffer again. This is backpressure, not silent central loss.

## 7. JetStream unavailable

Ingest does not ACK. Agents buffer. This is the correct failure.

## 8. PostgreSQL unavailable

Enrollment, idempotency, and ACK bookkeeping stop. Ingest does not ACK. Query and incident views degrade. Raw JetStream data already accepted remains until workers can commit idempotency state. Workers must not insert into ClickHouse if they cannot record idempotency, or duplicates become likely. The safer behavior is to pause workers.

## 9. Disk full on the agent

The agent warns, then pauses collection at the hard limit. It does not delete undelivered segments. Unread source files may rotate away during the pause. Health reports `collection_paused`.

## 10. Disk full on the platform

JetStream or ClickHouse writes fail. Ingest stops ACKing once durability cannot be guaranteed. Operators must add disk or reduce retention. `DiscardOld` is not used as an emergency valve for log batches.

## 11. Rotation during collection

Rename rotation is drained from the old descriptor. copytruncate is detected by identity and size, with the residual loss window documented in [rotation-handling.md](rotation-handling.md).

## 12. File deleted before read

If the agent still has the descriptor, it drains the inode. If the inode is already gone, the unread tail is unrecoverable and a gap is recorded.

## 13. inotify overflow

The agent reconciles all watched sources. Events dropped by the kernel queue are recovered by reading from checkpoints. Overflow is a metric.

## 14. Journal vacuum

If the saved cursor entry is gone, the agent records `journal_gap` and continues from the nearest entry. Missing journal entries are unrecoverable through the API.

## 15. Kernel ring overwrite

On `/dev/kmsg`, `-EPIPE` or a sequence jump records `kmsg_gap`. Overwritten kernel messages are unrecoverable from that interface.

## 16. Permission change

A previously readable source becomes `permission_denied`. Collection of that source stops. Other sources continue. The condition is visible in the UI.

## 17. Clock jump

`observed_at` and `received_at` remain available. Parsed timestamps with implausible skew are flagged. Correlation confidence drops.

## 18. Poison event

A batch that fails validation is not partially ACKed as full success. The protocol ACKs a batch only when the whole batch is accepted, or returns per-event rejection details that the agent quarantines explicitly. Partial silent acceptance is not allowed.

## 19. Duplicate delivery

Duplicates are expected after retries. The backend idempotency gate and `event_id` make them safe for operators. A duplicate outside the idempotency window is a known residual risk.

## 20. Corrupt local segment

Recovery quarantines the corrupt segment and raises a critical agent error. Later segments can still be sent. The corrupt range is a declared gap.

## 21. Unrecoverable summary

Data can be lost when:

- the source removes unread bytes before the agent reads them
- copytruncate races with the writer
- the kernel ring or volatile journal overwrites unread records
- journal vacuum deletes entries behind the cursor
- local disk or fsync fails before durability
- an operator deletes agent state
- retention expires data by policy

Each of these must be detectable or at least documented. Detection is mandatory for gaps the agent can observe.
