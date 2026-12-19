# Risk Analysis

Status: proposed  
Date: 2026-12-19

Risks are ordered by impact on production trust. Collection risks outrank feature risks.

## Critical

### C1. Log loss during rotation

- Risk: rename, truncate, or delete is mishandled and lines disappear.
- Why it is critical: this is the core reliability promise.
- Mitigation: inode plus fingerprint identity, drain old descriptors, periodic reconciliation, rotation tests with real writers.
- Validation: automated rotation suite with zero missing lines for rename-and-reopen, and explicit detection for copytruncate races.

### C2. Checkpoint advances before durable buffer write

- Risk: crash loses events that will never be re-read.
- Why it is critical: restart looks healthy while data is gone.
- Mitigation: fsync segment, then commit checkpoint. Crash tests at each boundary.
- Validation: kill -9 between read, fsync, and checkpoint; compare source and stored counts.

### C3. Silent drop under backpressure or full disk

- Risk: the agent or JetStream discards data to keep running.
- Why it is critical: operators cannot investigate what was deleted quietly.
- Mitigation: pause and alert; JetStream `DiscardNew`; quarantine instead of delete.
- Validation: fill buffer and stream limits; assert rejects, pauses, and no missing undelivered IDs.

### C4. copytruncate residual loss

- Risk: even a correct reader cannot recover lines lost inside the rotator.
- Why it is critical: many hosting defaults still use copytruncate.
- Mitigation: detect truncation and NUL holes, document the limitation, recommend rename-and-reopen.
- Validation: continuous writer plus `logrotate` copytruncate; measure loss separately from agent bugs.

### C5. Tenant data leak

- Risk: a missing tenant filter exposes logs across customers.
- Why it is critical: logs contain secrets and personal data.
- Mitigation: tenant from certificate or session, mandatory predicates, isolation tests.
- Validation: cross-tenant access attempts fail in API and storage queries.

### C6. Agent becomes a remote execution channel

- Risk: backend compromise or a protocol bug runs commands on every server.
- Why it is critical: the agent sits on production hosts.
- Mitigation: desired-state only, no command field, ignore unknown actions.
- Validation: protocol review and a test that unknown actions do not execute.

## High

### H1. inotify-only collection

- Risk: overflow or missed create events stall a source.
- Mitigation: directory watches plus periodic reconciliation and overflow handling.
- Validation: force reconciliation path and overflow handling in tests.

### H2. Journal cursor mishandling

- Risk: restart replays or skips system logs; vacuum gaps go unnoticed.
- Mitigation: seek, next, `test_cursor`, persist cursor after buffer write.
- Validation: restart and vacuum tests.

### H3. File identity by path or inode alone

- Risk: inode reuse resumes at a stale offset.
- Mitigation: device, inode, fingerprint, and generation.
- Validation: delete and recreate fixture.

### H4. ClickHouse schema chosen before query validation

- Risk: `ORDER BY` is immutable, and a wrong key makes explorer queries scan too much.
- Mitigation: document query patterns, then freeze schema only after `EXPLAIN` on sample data.
- Validation: schema review against the rules cited in [storage-design.md](storage-design.md).

### H5. ACK before durable central intake

- Risk: agent deletes local data while the platform has not stored it.
- Mitigation: ACK only after JetStream file persist.
- Validation: kill backend after receive and before persist; agent must resend.

### H6. Discovery misses real paths

- Risk: the product appears healthy while the failing service is not collected.
- Mitigation: config parsers, access-status reporting, manual sources.
- Validation: non-default config fixtures and permission-denied visibility.

### H7. Sensitive data stored in clear text

- Risk: tokens in logs become durable and searchable.
- Mitigation: dual redaction and restricted access.
- Validation: secret fixtures absent from buffer segments and ClickHouse rows.

### H8. False root-cause claims

- Risk: operators act on a confident but wrong cause.
- Mitigation: evidence scoring, confidence bands, no LLM-only conclusions.
- Validation: negative correlation fixtures.

### H9. Local disk exhaustion harms the monitored host

- Risk: buffering protects logs and then fills the server disk.
- Mitigation: max bytes, minimum free space, pause.
- Validation: disk-limit test.

### H10. Version skew between agent and backend

- Risk: upgrade breaks ingest and agents drop or stall.
- Mitigation: protocol negotiation and previous-version support.
- Validation: mixed-version integration test.

## Medium

### M1. Multiline parser mistakes

- Risk: records split or merged incorrectly.
- Mitigation: line-oriented default, opt-in parsers, raw retention.
- Validation: parser fixtures.

### M2. Clock skew

- Risk: timelines mislead correlation.
- Mitigation: multiple timestamps and quality flags.
- Validation: skewed replay.

### M3. Duplicate inflation after idempotency expiry

- Risk: very late retries double-count.
- Mitigation: long enough idempotency window, query collapse by event ID.
- Validation: delayed duplicate test.

### M4. Discovery load on large hosts

- Risk: frequent config walks cost CPU.
- Mitigation: intervals, config watches, timeouts.
- Validation: discovery benchmark on a host with many vhosts.

### M5. UI without evidence navigation

- Risk: incidents cannot be verified.
- Mitigation: incident to event to server to source links as a product requirement.
- Validation: UI review against that path once the UI exists.

### M6. Backup gap

- Risk: ClickHouse or PostgreSQL restore is untested.
- Mitigation: backup procedure in production readiness, restore drill.
- Validation: restore test before production claim.

### M7. Over-collection of low-value debug logs

- Risk: cost and noise hide incidents.
- Mitigation: severity and source policy, without dropping error logs by default.
- Validation: volume report per source.

### M8. Hosting panel variability

- Risk: panel support ships with false path assumptions.
- Mitigation: panel discoverers later, fixture-driven, no core hardcoding.
- Validation: panel fixtures from real layouts.

## Review rule

A critical risk without a failing test is not closed. Documentation alone does not retire C1, C2, C3, or C5.
