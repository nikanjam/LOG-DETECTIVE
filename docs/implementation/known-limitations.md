# Known Limitations

- Delivery is at-least-once. Duplicate event IDs are expected after some crashes.
- `copytruncate` can lose lines written after the last read and before truncate.
- A file deleted before the Agent opens it cannot be recovered.
- A rotated sibling is discovered only if its name is `basename.*` or `basename-*` in the same directory.
- An incomplete trailing line is not emitted as a complete record.
- Nginx discovery supports a documented subset, not the full Nginx language.
- Relative Nginx log paths are resolved against the main config directory.
- Journal collection requires Linux, cgo, and libsystemd.
- First journal start tails new entries and does not backfill history.
- The CGO-free build collects files and reports journal support as unavailable.
- Inotify is an optimization. Correctness depends on periodic reconciliation.
- Network filesystems may not emit useful inotify events; polling still runs.
- Allow-root checks use `/proc/self/fd` and assume Linux.
- ENOSPC was not induced on a full filesystem in this environment. Disk-low and buffer-full refusals were tested.
- Crash tests used SIGKILL of a child Agent. They do not exhaust every instruction boundary.
- The 10,000 events/sec measurement was a 3 second sustained run on one host, not a long production soak.
- No central backend, mTLS enrollment service, or multi-tenant ingestion exists yet.
