# ADR 0005: systemd Journal API for system logs

Status: Proposed  
Date: 2026-12-19

## Context

Kernel and service logs on modern Linux hosts are stored in the systemd journal. A collector needs a resume token and a way to wait for new entries.

## Decision

Use the Journal API and persist cursors. Do not use repeated `dmesg` execution as the primary collector. On hosts without a usable journal, read `/dev/kmsg` with a persisted sequence number, and tail classic syslog files when they are the actual service log.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| Periodic `dmesg` | Snapshot re-read, weak resume semantics, poor duplicate control |
| `journalctl -f` subprocess | Fragile parsing, extra process, weaker structured fields |
| `/proc/kmsg` | Destructive single-reader interface |
| File-only collection of `/var/log/syslog` | Misses hosts where the journal is the real store, and duplicates need policy anyway |

## Consequences

- Cursor resume must call `sd_journal_next()` and `sd_journal_test_cursor()`.
- Vacuum gaps are explicit.
- `/dev/kmsg` remains a lossy ring-buffer fallback.
- Journal permissions are granted by group membership, not by running the agent as root.

## Sources

- https://www.freedesktop.org/software/systemd/man/latest/sd_journal_get_cursor.html
- https://www.freedesktop.org/software/systemd/man/latest/sd_journal_seek_head.html
- Linux `Documentation/ABI/testing/dev-kmsg`
