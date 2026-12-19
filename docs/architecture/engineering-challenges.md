# Engineering Challenges

Status: proposed

Each challenge lists the problem, why it matters, when it happens, the proposed response, remaining limits, and how to test it.

## 1. Real log paths differ across systems

- Problem: services do not all write to distribution default paths.
- Why: a hardcoded collector silently misses the logs that matter.
- When: custom prefixes, virtual hosts, containers, panels.
- Response: config-driven discovery with defaults only as hints.
- Limit: unreadable config reduces discovery to hints.
- Test: fixture configs with non-default paths and includes.

## 2. Includes and effective service configuration

- Problem: the active path may be in an included file or a virtual host.
- Why: reading only the main config finds the wrong file or none.
- When: Nginx `include`, Apache vhosts, MySQL `includedir`.
- Response: recursive include parsing with loop detection.
- Limit: unusual config languages can be parsed incompletely.
- Test: nested includes, globs, and duplicate directives.

## 3. Hundreds of files at once

- Problem: per-file goroutines and unbounded reads exhaust CPU, memory, and descriptors.
- Why: hosting servers often have many vhost logs.
- When: shared hosting and busy reverse proxies.
- Response: bounded worker pool, byte budgets, descriptor caps.
- Limit: a very large source set increases reconciliation latency.
- Test: hundreds of files with one hot file, measure fairness and RSS.

## 4. Rotation and copytruncate

- Problem: names, inodes, and offsets change independently.
- Why: mishandling causes loss or duplicates.
- When: logrotate and application reopen.
- Response: identity tracking, drain old descriptors, truncation detection.
- Limit: copytruncate remains racy by design of the rotator.
- Test: real logrotate scenarios in [rotation-handling.md](rotation-handling.md).

## 5. Kernel logs without loss or duplication

- Problem: kernel messages can wrap, vacuum, or be collected twice.
- Why: memory and disk failures often appear first in kernel logs.
- When: journal vacuum, reboot, syslog also copying kernel lines.
- Response: journal cursors, gap events, one primary source.
- Limit: volatile journals and `/dev/kmsg` overwrite.
- Test: cursor resume, vacuum gap, kmsg sequence gap.

## 6. High traffic with bounded RAM

- Problem: reading faster than persisting grows memory queues.
- Why: the agent must stay safe on production hosts.
- When: access-log spikes.
- Response: bounded channels, backpressure, fixed read buffers.
- Limit: backpressure can pause reads and expose rotation risk.
- Test: load test with forced slow disk or slow sender.

## 7. Partial lines and multiline records

- Problem: a read can end mid-line, and some records span lines.
- Why: checkpointing a partial line drops or splits evidence.
- When: any file tail, PHP-FPM, database logs.
- Response: hold partial bytes, checkpoint only durable complete records, opt-in multiline rules.
- Limit: unknown multiline formats stay line-oriented.
- Test: restart with no trailing newline; multiline timeout flush.

## 8. Duplicate events

- Problem: at-least-once delivery and crash recovery resend data.
- Why: duplicates distort counts and incident evidence.
- When: retry, restart, ACK loss.
- Response: deterministic event IDs, batch IDs, backend idempotency.
- Limit: duplicates outside the idempotency window.
- Test: kill agent and backend at each durability boundary.

## 9. Network loss

- Problem: the backend can disappear while logs continue.
- Why: memory-only buffering loses the outage window.
- When: WAN failure, backend deploy, TLS failure.
- Response: local segments, retry with backoff, drain on recovery.
- Limit: local disk capacity.
- Test: 10-minute disconnect under load.

## 10. Unbounded local buffer growth

- Problem: a long outage can fill the disk.
- Why: a full disk can harm the monitored server itself.
- When: prolonged backend outage or stuck sender.
- Response: size limits, free-space floor, pause and alert.
- Limit: paused collection can miss rotated logs.
- Test: fill buffer to limit and assert no silent deletion.

## 11. Deleted or replaced files

- Problem: unread data can vanish, and inode numbers can be reused.
- Why: path-only checkpoints resume at the wrong offset.
- When: aggressive rotation, deploy scripts, manual deletion.
- Response: drain open descriptors, fingerprint identity, gap records.
- Limit: deletion while the agent is stopped is unrecoverable.
- Test: unlink with open descriptor; inode reuse fixture.

## 12. Agent CPU and disk I/O

- Problem: collection can contend with the workload being observed.
- Why: operators will remove an agent that harms the host.
- When: high line rates and frequent fsync.
- Response: group commit, read budgets, backend parsing.
- Limit: durability has an fsync cost that cannot be wished away.
- Test: host CPU and iowait during the agent benchmark.

## 13. Sensitive data

- Problem: logs contain passwords, tokens, and cookies.
- Why: central retention multiplies exposure.
- When: debug logs, access logs with query strings, mail logs.
- Response: agent and backend redaction, allow roots, RBAC.
- Limit: unknown secret formats can pass through.
- Test: redaction fixtures and tenant isolation tests.

## 14. Clock skew and bad timestamps

- Problem: source clocks disagree, and some lines have no usable time.
- Why: correlation can reverse cause and effect.
- When: unsynced hosts, custom app formats, locale dates.
- Response: store source, observed, and received times with quality flags.
- Limit: badly skewed source time remains uncertain.
- Test: skewed fixtures must lower RCA confidence.

## 15. ClickHouse volume

- Problem: small inserts, bad keys, and long retention degrade the cluster.
- Why: log search and ingest share the same store.
- When: many agents, high cardinality labels, unbounded TTL.
- Response: batched native inserts, tenant-first key, TTL, rollups.
- Limit: `ORDER BY` is hard to change later.
- Test: part counts, `EXPLAIN`, retention drop, query latency.

## 16. RCA false positives

- Problem: coincident errors look causal.
- Why: a wrong root cause wastes incident response.
- When: noisy shared hosts and overlapping failures.
- Response: dependency and pattern evidence, confidence bands, gap disclosure.
- Limit: incomplete telemetry leaves ambiguity.
- Test: negative fixtures with unrelated simultaneous errors.

## 17. Service config changes

- Problem: a reload can move log paths.
- Why: the agent can keep tailing a stale file or miss the new one.
- When: vhost changes, panel updates, package upgrades.
- Response: periodic and event-driven rediscovery, stable source IDs, drain old files.
- Limit: config changes during agent downtime are seen only at next discovery.
- Test: change Nginx log path and assert inventory update without duplicate source IDs.

## 18. Agent version compatibility

- Problem: old agents and new backends will coexist.
- Why: hosts are not upgraded at once.
- When: rolling upgrades.
- Response: protocol versions, current and previous support, buffering on rejection.
- Limit: very old agents eventually need a manual upgrade.
- Test: compatibility matrix in CI once code exists.

## 19. Multi-tenancy

- Problem: one query bug can leak another customer's logs.
- Why: logs often contain credentials and personal data.
- When: shared SaaS or a hosting provider deployment.
- Response: tenant from identity, mandatory query predicates, isolation tests.
- Limit: self-hosted single-tenant installs still keep the column so the model does not fork.
- Test: cross-tenant API and ClickHouse query tests.

## 20. Self-observability

- Problem: a silent collector failure looks like a quiet system.
- Why: missing logs invalidate RCA.
- When: permission loss, buffer pause, sender failure, parser failure.
- Response: heartbeats, source status, gap events, platform metrics.
- Limit: if the agent cannot write health state, the backend only sees staleness.
- Test: inject each failure and assert a visible status within the heartbeat interval.
