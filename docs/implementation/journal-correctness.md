# Journal Correctness

## Timestamps

Journal events keep three times:

- `timestamp`: `__REALTIME_TIMESTAMP` from `sd_journal_get_realtime_usec`
- `observed_at`: time the Agent read the entry
- backend `received_at`: assigned later by the backend, not by the Agent

The native reader no longer uses `time.Now()` as the source timestamp.

## Cursor recovery

- A saved cursor is sought with `sd_journal_seek_cursor`.
- The next entry is checked with `sd_journal_test_cursor`.
- If the saved entry is gone, the Agent emits `journal_gap` and continues from the nearest entry.
- The cursor is stored only after the batch is appended and the buffer is synced.
- First start seeks to the tail and does not replay historical journal entries.

`sd_journal_seek_tail` positions after the newest entry. The reader then calls `sd_journal_previous` so a later `sd_journal_next` observes entries written after startup.

## Unavailable journal

Journal collection requires Linux, cgo, and libsystemd.

| Build | Journal | File collection |
|---|---|---|
| Linux amd64 or arm64 with cgo and libsystemd | Enabled | Enabled |
| `CGO_ENABLED=0` | Stub reports unavailable | Enabled |
| Non-Linux | Stub reports unavailable | Not the supported Agent platform |

If journal support is enabled in config and the collector cannot start, health marks the journal source `unsupported` or `error`. It is not reported as a healthy active source. File collection continues.

## Permissions and vacuum

The process must be allowed to read the local journal. Vacuum or rotation that removes the saved cursor is a gap, not a silent resume. Boot ID is taken from the journal entry when present.
