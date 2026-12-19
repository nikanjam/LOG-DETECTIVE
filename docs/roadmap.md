# Roadmap

Status: proposed execution order  
Rule: do not start a later phase by weakening collection reliability.

## Phase 1 — Architecture and foundation

Status: documentation drafted, review pending.

Deliverables:

- architecture docs
- ADRs
- risk analysis
- API outline
- open decisions

Exit criteria:

- architecture review accepts or revises the ADRs
- open questions that block Phase 2 are answered
- repository has a normal Git history on top of the existing initial commit

No broad product implementation in this phase.

## Phase 2 — Agent MVP

Build order:

1. Repository skeleton, agent config, structured logs, graceful shutdown.
2. SQLite state and segment buffer with crash recovery tests.
3. File identity, incremental reader, partial-line handling.
4. Rotation suite: rename, create, truncate, delete, restart.
5. Directory watch plus periodic reconciliation.
6. Nginx config discovery and manual file sources.
7. Journal reader with cursor persistence.
8. Redaction of a small secret set.
9. Batch sender with retry, using a local fake backend first.
10. Heartbeat and local health.
11. Benchmark: throughput, RSS, rotation under load, 10-minute outage, kill -9.

Exit criteria:

- rotation and crash tests pass
- no silent buffer deletion
- benchmark report checked into the repo or CI artifacts

Out of scope for this phase: panel discovery, full RCA, polished UI.

## Phase 3 — Central ingestion

Build order:

1. Compose stack: PostgreSQL, ClickHouse, NATS, Go API, Nginx.
2. Enrollment, mTLS, revocation.
3. Batch validation and JetStream persistence before ACK.
4. Idempotent batch handling.
5. Worker insert into ClickHouse with batching.
6. Source inventory storage.
7. Minimal log explorer API and a plain UI page.
8. Agent integration test against the real backend.

Exit criteria:

- agent outage test works against the real backend
- revoked agent cannot ingest
- ClickHouse pause does not lose ACKed batches

## Phase 4 — Log intelligence

1. Parser framework and Nginx, syslog, journal, PHP-FPM parsers.
2. Timestamp quality handling.
3. Fingerprinting and error groups.
4. Basic correlation inputs and incident creation rules.
5. Error group and incident UI paths.

Exit criteria:

- repeated errors collapse into groups
- parse failures remain visible
- an incident links to evidence events

## Phase 5 — Root cause analysis

1. Dependency map from discovery plus operator edits.
2. Evidence scoring and ranked causes.
3. Explanation with citations and confidence.
4. Optional narrow host signals for memory and disk.
5. Optional LLM explanation that cannot add uncited claims.

Exit criteria:

- fixture incident ranks the expected cause
- negative fixture does not receive high confidence
- explanation cites stored evidence

## Phase 6 — Production readiness

1. Multi-tenant enforcement tests.
2. RBAC and audit logs.
3. Retention operations and backups.
4. Restore drill.
5. Load tests for 10, 50, and 200 agents if the environment allows.
6. Security tests from the security architecture.
7. Metrics, alerts, and install packaging.
8. Upgrade and protocol compatibility test.

Exit criteria:

- restore works
- isolation tests pass
- documented install does not require the agent to run as root
- known unrecoverable loss cases are visible in operations docs

## Later, not scheduled into the MVP

- cPanel and DirectAdmin discoverers
- Docker and Kubernetes collectors
- ClickHouse replication
- JetStream clustering
- multi-node UI HA

## Suggested first implementation slice after review

The first coding slice should be the file tailer, checkpoint, and buffer, with tests, before discovery breadth or UI work. That matches the reliability priority.
