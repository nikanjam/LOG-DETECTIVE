# Open Questions

Status: needs product decisions before or during the start of implementation

These questions do not block writing the architecture. The ones marked blocking should be answered before Phase 2 code freezes behavior.

## Blocking for Phase 2

1. First-read policy for a newly discovered large file: read from the beginning, or tail from the end and require explicit backfill?
2. Default local buffer size and minimum free disk for a typical monitored server?
3. Is the first supported environment systemd-only, with `/dev/kmsg` as a later fallback, or must non-systemd hosts work in the agent MVP?
4. May the installer add the agent user to `systemd-journal` and `adm`, and create ACLs on discovered log paths?
5. Is the first release self-hosted for one organization, with tenant IDs present but no public SaaS signup?

## Blocking for Phase 3

6. Private CA operated by the platform, or an existing customer CA?
7. Default raw-log retention: is 30 days acceptable?
8. Expected initial fleet size for the first real deployment: under 10 servers, or already tens to hundreds?
9. Should the UI be English only at first?

## Important but not blocking the tailer

10. Which distribution and panel should be the first real fixture set: Ubuntu with Nginx, or a cPanel host?
11. Are application logs under `/home` in scope for the MVP through manual paths only?
12. Is Docker log collection required before the first production trial?
13. Should host metrics such as memory be added before RCA, given the motivating example uses RAM pressure?
14. Who operates upgrades of agents in the first release?
15. Is there a required air-gapped install path?

## Design defaults if no answer arrives

Until a decision is recorded, implementation should use these defaults and keep them configurable:

- New large files are tailed from the end, and the source records that choice.
- systemd journal is required for the MVP; `/dev/kmsg` follows immediately after the file tailer is reliable.
- Self-hosted single organization, tenant column enabled.
- Platform-operated private CA for agent certificates.
- 30-day raw retention.
- English UI first.
- Manual paths allowed under an explicit allow root.
- No Docker or panel discoverer in the agent MVP.
