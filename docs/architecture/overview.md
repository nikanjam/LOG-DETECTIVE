# Architecture Overview

Status: proposed baseline for review  
Date: 2026-12-19  
Scope: Phase 1 architecture. No product implementation is included.

## 1. What this system is

Log Detective is a distributed log intelligence platform for Linux servers. It has two runtime parts:

1. A Go agent on each monitored server.
2. A central platform that ingests, stores, correlates, and explains log evidence.

The product goal is root-cause investigation. Log viewing and search are required, and they are not the whole product.

A typical investigation the platform must support:

1. Nginx records an upstream timeout.
2. PHP-FPM records that the worker limit was reached.
3. The kernel records memory pressure.
4. Host memory usage rises in the same window.
5. The platform opens an incident, attaches the evidence, and ranks likely causes with an explicit confidence. Time proximity alone is not treated as causation.

## 2. Repository inspection

Verified on 2026-12-19:

| Check | Result |
|---|---|
| Local workspace | Empty working tree. No commits on the local `main` branch. |
| Remote | `https://github.com/nikanjam/LOG-DETECTIVE.git` |
| Remote `main` | Commit `0f6b4ea`, message `Initial commit` |
| Remote files | `README.md` containing only `# LOG-DETECTIVE` |
| Existing product code, tests, deploy files | None |

This is a new project. The stub README is preserved in expanded form. No existing source file was deleted.

Local Git state is behind the remote: the local branch has no commits, while `origin/main` exists. Documentation was written into the working tree. Nothing was committed.

## 3. Assumptions and verified facts

These are separated so later implementation does not treat a preference as a measured fact.

### Verified facts used by this design

- Linux file descriptors refer to an open file description. Rename or unlink does not invalidate an already open descriptor. See `unlink(2)` and `open(2)`.
- `inotify` watches are inode-based when a file is watched directly. The event queue is bounded. Overflow emits `IN_Q_OVERFLOW` and drops events. See `inotify(7)`.
- `logrotate` `copytruncate` copies a file and then truncates it. The man page states that logging data can be lost in the interval between copy and truncate.
- systemd journal cursors are opaque. After `sd_journal_seek_cursor()`, the caller must advance with `sd_journal_next()`. If the exact entry is gone, the API seeks to the nearest entry. `sd_journal_test_cursor()` is required to detect that case. A journal object is not safe for concurrent use by multiple threads. See the `sd-journal` man pages.
- `/dev/kmsg` is a circular kernel buffer. Readers can observe overwrite through `-EPIPE` and 64-bit sequence numbers. It is not a durable historical log. See Linux `Documentation/ABI/testing/dev-kmsg`.
- ClickHouse `ORDER BY` cannot be changed after table creation. Insert batching and TTL-aligned partitioning are documented operational requirements. See the ClickHouse best-practice rules cited in [storage-design.md](storage-design.md).
- NATS JetStream consumers can provide at-least-once delivery. JetStream has no built-in dead-letter queue. `DiscardOld` silently drops the oldest messages when a stream limit is hit.

### Assumptions that still need product confirmation

- The first deployable product is self-hosted for one organization, with tenant columns present from the start so multi-tenancy is not a later rewrite.
- The first supported hosts are systemd-based Linux distributions: Debian/Ubuntu and RHEL-family, on `amd64` and `arm64`.
- The first reliability target is one busy host producing several thousand log lines per second, then 10, 50, and 200 hosts. These numbers are design targets, not measured results.
- Hosting-panel layouts for cPanel and DirectAdmin vary. Panel discovery is a later collector, not a hardcoded path list in the agent core.
- Raw log retention defaults to 30 days unless the operator chooses otherwise.

## 4. Architectural style

The backend starts as a modular monolith in Go. Ingestion, query, and background analysis live in one deployable service with internal module boundaries. Workers become separate processes only when a measured bottleneck requires it.

The agent is a separate Go binary. It never executes commands requested by the backend.

```mermaid
flowchart LR
  subgraph hosts [Linux hosts]
    A1[Agent]
    A2[Agent]
    A3[Agent]
  end

  subgraph platform [Central platform]
    NGX[Nginx TLS edge]
    API[Go modular monolith]
    NATS[NATS JetStream]
    PG[(PostgreSQL)]
    CH[(ClickHouse)]
    UI[Next.js UI]
  end

  A1 -->|mTLS batches and heartbeat| NGX
  A2 -->|mTLS batches and heartbeat| NGX
  A3 -->|mTLS batches and heartbeat| NGX
  NGX --> API
  API --> NATS
  API --> PG
  NATS --> API
  API --> CH
  UI --> NGX
  API --> UI
```

## 5. Final recommended architecture

| Concern | Decision | Why |
|---|---|---|
| Agent language | Go | Static binary, predictable concurrency, strong Linux and TLS ecosystem |
| Backend shape | Go modular monolith | One operational unit until a bottleneck is measured |
| Frontend | Next.js and TypeScript, Tailwind CSS, shadcn/ui | Matches the requested operator UI |
| Control-plane data | PostgreSQL | Transactions, RBAC, incidents, agent identity |
| Log data | ClickHouse | High-volume append and time-range analytics |
| Internal transport | NATS JetStream | Durable handoff so agent ACK does not wait for ClickHouse |
| Cache | No Redis in the first release | No proven requirement yet |
| Agent state | SQLite | Sources, checkpoints, buffer catalog, identity |
| Agent event buffer | Append-only segment files | Sequential durable queue for burst traffic |
| File watch | Directory inotify plus periodic reconciliation | inotify events can be lost |
| System logs | systemd Journal API with cursors | Durable, seekable, not a `dmesg` loop |
| Non-systemd kernel logs | `/dev/kmsg` with persisted sequence number | Fallback only, with explicit overwrite semantics |
| Delivery | At-least-once, deterministic event IDs | Exactly-once is not claimed |
| Analysis | Rules and evidence scoring first | An LLM may explain a ranked result, not invent a cause |
| Deployment | Docker Compose behind Nginx | Enough for the first production self-hosted install |
| Agent privilege | Dedicated user, group or ACL reads | Continuous root is not required |

Details and rejected alternatives are in [the ADR index](../decisions/adr/README.md).

## 6. Data flow

```text
Discover source
    -> open and identify file or journal
    -> read incrementally
    -> frame complete records
    -> redact secrets
    -> persist event to local buffer
    -> persist checkpoint in the same durability step
    -> send batch over mTLS
    -> backend validates and persists batch to JetStream
    -> backend ACKs the batch
    -> agent marks batch delivered
    -> workers normalize, fingerprint, store, correlate
```

The agent must not advance a checkpoint before the corresponding events are durable locally. The backend must not ACK an agent batch before that batch is durable in JetStream.

## 7. Reliability contract

The collection contract is:

- At-least-once delivery from agent to durable backend intake.
- Idempotent handling of duplicate event IDs.
- No silent deletion of undelivered events.
- Explicit accounting when data cannot be recovered.

Unrecoverable or only partially recoverable cases are listed in [failure-scenarios.md](failure-scenarios.md). The most important ones:

- `copytruncate` can drop lines in the copy/truncate race, and a non-`O_APPEND` writer can hide truncation behind a sparse hole.
- A file can be rotated and deleted before the agent reads the unread tail, especially if collection is paused because the local buffer is full.
- Journal vacuuming can remove entries behind a saved cursor.
- `/dev/kmsg` can overwrite unread kernel records.
- Disk failure or `fsync` that the storage stack does not honor can lose the last local writes.
- Agent process crash after a successful backend ACK is safe. Crash before local persist means the file or journal is re-read, which can duplicate events but should not drop them if the source still exists.

## 8. Document map

| Document | Purpose |
|---|---|
| [agent-architecture.md](agent-architecture.md) | Agent process model, modules, lifecycle |
| [discovery-engine.md](discovery-engine.md) | Extensible source discovery |
| [log-collection.md](log-collection.md) | Tailer, framing, backpressure |
| [rotation-handling.md](rotation-handling.md) | Rename, truncate, delete, inode reuse |
| [journal-collection.md](journal-collection.md) | Journal API and non-systemd fallback |
| [buffering-and-delivery.md](buffering-and-delivery.md) | Local durability and send protocol |
| [ingestion-architecture.md](ingestion-architecture.md) | Central intake and JetStream |
| [processing-pipeline.md](processing-pipeline.md) | Normalize, fingerprint, detect |
| [storage-design.md](storage-design.md) | PostgreSQL and ClickHouse design |
| [correlation-and-rca.md](correlation-and-rca.md) | Correlation and root-cause ranking |
| [security-architecture.md](security-architecture.md) | Identity, privilege, redaction, tenancy |
| [scalability.md](scalability.md) | Bottlenecks and benchmark plan |
| [failure-scenarios.md](failure-scenarios.md) | Failure behavior |
| [risk-analysis.md](risk-analysis.md) | Prioritized risks |
| [engineering-challenges.md](engineering-challenges.md) | Twenty engineering challenges |
| [event-schema.md](event-schema.md) | Canonical event |
| [data-model.md](data-model.md) | Control-plane entities |
| [../api/overview.md](../api/overview.md) | HTTP API outline |
| [../roadmap.md](../roadmap.md) | Build order |
| [../open-questions.md](../open-questions.md) | Decisions needed before coding |

## 9. What this phase does not do

- No agent, backend, or UI implementation.
- No claim that throughput targets have been measured.
- No microservice split.
- No LLM-based autonomous root-cause declaration.
