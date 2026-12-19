# Log Collection

Status: proposed  
Priority: highest implementation priority

## 1. Goal

Collect new log records from many sources without re-reading whole files, without unbounded memory growth, and without losing records that are still present on disk when the agent is healthy.

The tailer is the most important piece of product code. A simpler tailer that handles rotation, truncation, restart, and backpressure correctly is preferred over a broader feature set.

## 2. Collection flow

```mermaid
flowchart TD
  D[Discovered source] --> O[Open and identify]
  O --> R[Read from durable cursor]
  R --> P{Complete record?}
  P -->|no| H[Hold partial bytes]
  H --> R
  P -->|yes| M[Multiline assembler if configured]
  M --> E[Create event with deterministic ID]
  E --> X[Redact]
  X --> B[Append to durable buffer]
  B --> C[Persist checkpoint]
  C --> R
  R --> W{inotify or poll wakeup}
  W --> R
  Q[Periodic reconciliation] --> O
```

## 3. File identity

A path is not a file. An inode alone is not a durable identity, because Linux can reuse inode numbers after deletion.

The file reader stores:

| Field | Use |
|---|---|
| `path` | How to find the current name |
| `st_dev` | Device |
| `st_ino` | Inode while the file exists |
| `fingerprint` | Hash of the first complete record, or of the first bytes if the file has no newline yet |
| `size` | Truncation and growth detection |
| `offset` | Next byte to read |

Resume logic:

1. If the open descriptor still matches the checkpointed device and inode, continue from the checkpointed offset.
2. If the path now points to a different device or inode, the previous file was replaced. Drain or close the old identity according to [rotation-handling.md](rotation-handling.md), then open the new file.
3. If device and inode match but size is smaller than the offset, the file was truncated.
4. If device and inode match, size is compatible, but the fingerprint changed, treat the file as replaced content and emit a source-reset event. This catches unusual rewrite patterns.
5. After restart, never trust path alone.

Vector's documentation makes the same distinction: fingerprinting exists because inode numbers can be reused. Log Detective stores both inode identity and a content fingerprint. Inode is the fast path while the file is alive. Fingerprint is the restart and reuse check.

Grafana Alloy's file source, as documented, keys positions by path and labels. That is weaker for copytruncate and replacement. This design does not copy that position model.

## 4. Incremental reading

- Open with read-only access.
- Seek to the durable offset.
- Read into a fixed buffer, initially 64 KiB, configurable.
- Split on `\n`.
- Keep a trailing partial line in memory, with a hard maximum length. If a line exceeds the maximum, emit a truncated-record event and resynchronize at the next newline. Do not grow memory without bound.
- Do not checkpoint a partial line as consumed. The offset advances only through bytes that are part of durable complete records, plus an explicit partial-line byte count stored beside the checkpoint so restart can resume the fragment.

Default first-read behavior for a newly discovered file:

- If the file is new to this agent and smaller than a configured bootstrap limit, read from the beginning.
- If the file is large and already old, start at the end and record `bootstrap=tail`. Historical backfill is an explicit operator action.

The exact bootstrap threshold is an open question. The important rule is that the choice is recorded, not silent.

## 5. Watching and reconciliation

`inotify` is an optimization. It is not the correctness mechanism.

Design:

- Watch directories, not only file names, with `IN_CREATE`, `IN_MOVED_TO`, `IN_MOVED_FROM`, `IN_DELETE`, `IN_ATTRIB`, and `IN_MODIFY` as useful signals.
- Also keep the file descriptor open and read until EOF, then wait.
- Run periodic reconciliation, initially every 2 seconds, configurable. Reconciliation stats every active path, compares identity and size, and repairs missed events.
- On `IN_Q_OVERFLOW`, discard trust in the event stream and reconcile every watched source.
- Respect `max_user_watches`. If a watch cannot be added, continue with polling for that source and report degraded watch status.

`inotify(7)` also notes that network filesystems may not emit usable events. Sources on such filesystems are polling-only.

## 6. Descriptor management

- One open descriptor per actively read file identity.
- After rename, keep the old descriptor until the old file is fully read and idle.
- Close descriptors for drained rotated files promptly so deleted inodes can be released.
- Cap open descriptors. When the cap is reached, prefer polling cold files over holding every historical rotated file open.
- Never follow a symlink outside the allow roots without an explicit policy. Record the resolved path.

## 7. Fairness and throughput

A host may have one hot access log and hundreds of quiet files.

- Each read cycle has a byte budget per source.
- The scheduler round-robins sources that have unread data.
- A source that hits its budget yields.
- Backpressure from the buffer pauses the scheduler. Pausing is preferable to dropping, and it has a failure mode: unread data can be rotated away. Health must show pause duration and unread bytes.

## 8. Multiline records

Some sources emit records that span lines: PHP-FPM stack traces, database logs, Java exceptions.

Multiline assembly is parser-specific and opt-in per source:

- A start pattern begins a record.
- Following lines that match the continuation rule are appended.
- A timeout flushes an unfinished record so a missing continuation cannot pin memory forever.
- The checkpoint advances only when the assembled record is durable, or when the source is configured as line-oriented.

Until a parser is validated, the source stays line-oriented and the raw lines remain available.

## 9. Event creation

For each complete record the agent creates an event before buffering. The event ID is deterministic. See [event-schema.md](event-schema.md).

The agent attaches:

- source ID, path, device, inode, start offset, end offset
- observed timestamp from the agent clock
- raw message
- parser hint
- hostname and boot ID

Full normalization happens in the backend. The agent does light extraction only when needed for redaction or multiline framing.

## 10. Clock and invalid timestamps

The agent always records `observed_at` from its own clock. Parsed source timestamps are backend work. If the host clock jumps, observed time and later backend `received_at` still order ingestion. Correlation uses source time when the parser marks it valid, and otherwise falls back to observed time with a quality flag.

## 11. What the collector must not do

- Re-read a whole file on every poll.
- Depend only on inotify.
- Checkpoint before the buffer write is durable.
- Drop records because a channel is full.
- Treat `copytruncate` as lossless.
- Run `dmesg` in a loop for kernel logs.

## 12. Tests required before the tailer is considered done

- Continuous append at a measured high rate.
- Restart with a partial line at EOF.
- Rename rotation while the writer keeps the old inode open.
- Create of a new file at the old path.
- Truncate in place.
- Delete while a descriptor is open.
- Delete after the agent is stopped.
- inotify overflow simulation or forced reconciliation path.
- Permission loss and later recovery.
- Buffer full, then drain, with no silent drop.
- Crash after buffer fsync and before checkpoint, then restart, proving duplicates are detectable by event ID and no durable record is skipped.
