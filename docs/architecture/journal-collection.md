# Journal Collection

Status: proposed

## 1. Decision

On systemd hosts, kernel and system logs are collected through the systemd Journal API, not by repeatedly running `dmesg`, and not by scraping `journalctl` output as the primary method.

Official API behavior that this design depends on:

- `sd_journal_open()` opens a journal context.
- A cursor from `sd_journal_get_cursor()` identifies the current entry. The cursor is opaque.
- `sd_journal_seek_cursor()` seeks to that cursor. If the entry is gone, the API seeks to the nearest entry in time.
- After a seek, the caller must call `sd_journal_next()` before reading fields.
- `sd_journal_test_cursor()` checks whether the current entry is the sought entry. Cursor strings are not unique identifiers and must not be compared as plain strings for equality of position.
- New entries are waited for with `sd_journal_get_fd()` plus `sd_journal_process()`, or with `sd_journal_wait()`.
- `sd_journal_process()` can return `SD_JOURNAL_APPEND` or `SD_JOURNAL_INVALIDATE`. Invalidation means journal files were added or removed, for example by rotation or vacuum.
- One thread at a time may use a given journal object.
- Journal wakeups are not always immediate. Network filesystems may require timeout-based polling. `sd_journal_get_timeout()` exists for that case.

Sources:

- https://www.freedesktop.org/software/systemd/man/latest/sd_journal_get_cursor.html
- https://www.freedesktop.org/software/systemd/man/latest/sd_journal_seek_head.html
- https://www.freedesktop.org/software/systemd/man/latest/sd_journal_next.html
- https://www.freedesktop.org/software/systemd/man/latest/sd_journal_get_fd.html

## 2. Read loop

```text
open journal
if durable cursor exists:
    seek_cursor
    next
    if test_cursor fails:
        emit journal_gap
        continue from the nearest available entry
else:
    apply bootstrap policy
loop:
    read fields for current entry
    persist event
    persist cursor
    next
    if end:
        wait for append or timeout
        process
        if INVALIDATE:
            reconcile cursor with test_cursor
```

The checkpoint stores:

- cursor string
- boot ID of the last entry
- realtime timestamp of the last entry
- monotonic timestamp when useful for diagnostics

The cursor is persisted only after the event is durable in the local buffer.

## 3. What is collected

The default journal source is the local system journal, with filters applied after read or through journal matches:

- kernel transport entries
- system service units that do not already have a more specific file source

Deduplication rule: if a service writes the same stream both to a file that the agent tails and to the journal, discovery must pick one primary source. Collecting both without a duplicate policy will double-count. The initial policy is:

- Prefer the service file when discovery found an explicit file path.
- Use the journal for units whose output goes to the journal and for kernel messages.
- Record the choice in the source inventory.

## 4. Permissions

The agent user should read the journal through group membership, commonly `systemd-journal`, rather than by running as root.

If journal access is denied, the source status is `permission_denied`. The agent does not silently fall back to a privileged `dmesg`.

## 5. Vacuum and gaps

`journalctl --vacuum` and journal rotation can delete the entry named by a saved cursor. After seek, `test_cursor` fails. The agent:

1. Emits `journal_gap` with the old cursor and the new nearest cursor.
2. Continues from the nearest available entry.
3. Does not claim the missing entries were collected.

This is an explicit unrecoverable gap.

## 6. Boots

A reboot starts a new boot ID. The journal cursor remains the resume token across boots when the old entries are still stored. If persistent journal storage is disabled and the journal is volatile, reboot loses history. Discovery records whether journal storage is persistent. Volatile journals are a documented collection limitation.

## 7. Non-systemd fallback

Hosts without a usable journal need a different kernel path.

Primary fallback: `/dev/kmsg`.

Verified `/dev/kmsg` behavior from the kernel ABI document:

- Each `read()` returns one record.
- The first read after `open()` returns the first message still in the buffer.
- Records carry a 64-bit sequence number.
- If records are overwritten while the device is open, the next read returns `-EPIPE` and the position moves to the next available record.
- Sequence numbers allow the reader to compute how many records were lost.
- Seek supports only documented positions such as start and end.
- Continuation fragments exist and are not always reliable.

Fallback algorithm:

1. Open `/dev/kmsg`.
2. If a sequence number was checkpointed, read forward and skip records at or below that sequence.
3. If the saved sequence is older than the oldest available record, emit `kmsg_gap` with the lost count when it can be calculated.
4. Persist the last durable sequence after the buffer write.
5. On `-EPIPE`, emit `kmsg_gap` and continue.

`/dev/kmsg` is a ring buffer. It is not equivalent to the journal. If the agent is stopped long enough for the buffer to wrap, unread kernel messages are lost.

Access: when `kernel.dmesg_restrict=1`, opening `/dev/kmsg` requires `CAP_SYSLOG`. The preferred deployment grants that capability to the agent binary or uses journal access instead. Full root is not required. See the kernel sysctl documentation for `dmesg_restrict`.

Classic syslog files such as `/var/log/syslog` or `/var/log/messages` are collected by the file tailer when they exist. They are complementary to kernel collection, not a replacement for a cursor-based kernel reader. Some syslog daemons already include kernel messages, so discovery must avoid double collection when that is detectable.

`/proc/kmsg` is rejected as the primary interface because it is a destructive single-reader interface.

Repeated `dmesg` execution is rejected as the primary method because it re-reads a snapshot, complicates deduplication, and does not provide a durable cursor.

## 8. Implementation boundary

Journal access is isolated behind a small interface:

```text
JournalReader
  Open()
  SeekCursor(cursor)
  Next()
  CurrentEvent()
  Cursor()
  Wait(timeout)
  Close()
```

The production implementation calls `libsystemd`. Tests can use a fake reader. The rest of the agent does not import C types.

## 9. Tests

- Resume from a saved cursor after restart, with no gap and no full replay.
- Delete or simulate a missing cursor entry and assert `journal_gap`.
- Journal invalidation during vacuum or rotation.
- Permission denied.
- Agent restart across a boot, when persistent journal storage is available.
- `/dev/kmsg` sequence resume.
- `/dev/kmsg` overwrite while the reader is slow, asserting a gap event rather than silent continuation.
- No duplicate kernel events when both journal and a syslog file contain kernel lines, according to the chosen primary-source rule.
