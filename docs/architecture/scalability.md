# Scalability and Performance

Status: proposed  
All capacity numbers in this document are targets for testing. None of them are measured results yet.

## 1. Deployment architecture

The first production shape is a single-node or small Compose deployment. Agents stay outside that node.

```mermaid
flowchart TB
  subgraph serverA [Monitored server]
    AG1[logdetective-agent]
    DISK1[(local buffer)]
    AG1 --- DISK1
  end

  subgraph serverB [Monitored server]
    AG2[logdetective-agent]
  end

  subgraph compose [Central host Docker Compose]
    NGX[Nginx]
    WEB[Next.js]
    APP[Go platform]
    NATS[NATS JetStream]
    PG[(PostgreSQL)]
    CH[(ClickHouse)]
    PROM[Prometheus]
    NGX --> WEB
    NGX --> APP
    APP --> NATS
    APP --> PG
    APP --> CH
    PROM --> APP
    PROM --> AG1
  end

  AG1 -->|mTLS| NGX
  AG2 -->|mTLS| NGX
```

Prometheus scrapes platform metrics. Agent metrics arrive through heartbeat and a local metrics endpoint that the platform can summarize. OpenTelemetry traces are added for backend request paths after the ingest path works.

## 2. Scale scenarios

| Scenario | What must remain true | Likely first bottleneck |
|---|---|---|
| One server, several sources | Tail, checkpoint, send | Disk fsync and hot-file read loop |
| One server, thousands of lines per second | Bounded memory, no re-read, durable buffer | fsync frequency, JSON encoding, sender batching |
| 10 servers | Enrollment, heartbeat, ingest | Usually still disk and ClickHouse inserts |
| 50 servers | Fair ingest and query isolation | ClickHouse parts if batches are small |
| 200 servers | Connection count, rate limits, storage growth | JetStream disk, ClickHouse merges, UI query fan-out |
| Thousands of sources | Watch limits, descriptor limits, discovery cost | inotify watches and reconciliation CPU |
| Sudden log spike | Backpressure, no silent drop | Agent buffer disk and JetStream max bytes |
| Network loss | Local durability and retry | Agent disk |
| Agent restart | Checkpoint recovery | Recovery scan of segments |
| Backend restart | JetStream and database recovery | Worker lag after restart |
| ClickHouse pressure | Intake still ACKs while JetStream has room | Worker `MaxAckPending` and stream size |
| Agent disk full | Pause and alert | Unread source rotation |
| Config change while running | Reconcile readers without reset | Discovery bugs that recreate source IDs |

## 3. Agent bottlenecks

- Too many open files.
- Reconciliation that stats thousands of paths too often.
- Per-event fsync.
- Unbounded partial-line or multiline buffers.
- One hot file starving quiet files.
- Compression or heavy parsing on the agent. Parsing stays mostly on the backend for this reason.

Mitigations are already in the collector design: bounded pools, group commit, byte budgets, and backend-side parsing.

## 4. Platform bottlenecks

- Ingest API CPU for decompression and validation.
- PostgreSQL idempotency writes per batch. Keep the idempotency key at batch level for the hot path, and event-level only where needed.
- JetStream disk.
- ClickHouse insert part pressure.
- Explorer queries without tenant and time filters.
- Incident correlation that scans raw logs for every event. Correlation should consume detections and bounded windows, not the full firehose.

## 5. Horizontal growth path

Do this only when measurements require it:

1. Run ingest and workers as two processes of the same codebase.
2. Add ClickHouse disk and then a replica.
3. Cluster JetStream.
4. Put PostgreSQL on managed or replicated storage.

Do not start with a service per pipeline stage.

## 6. Load testing and benchmarks

A benchmark harness is part of Phase 2 and Phase 6, not an optional extra.

### Agent benchmarks

- Lines per second sustained, with p99 read-to-durable latency.
- CPU, RSS, open descriptors, disk write bytes.
- Rotation during load, with lost-line and duplicate-line counts.
- Restart recovery time.
- 10-minute backend outage.

### Platform benchmarks

- Batches per second to ACK.
- Time from ACK to ClickHouse visibility.
- Explorer query latency for a fixed tenant and time window.
- Behavior when ClickHouse is paused.

### Pass criteria

Pass criteria are set before the run. A candidate gate for the agent MVP:

- No missing lines in rename-rotation tests.
- Duplicates only where the crash test predicts them, and identical event IDs.
- RSS stays within the budget chosen for that test host.
- Buffer drain completes after connectivity returns.

The exact numeric budget is chosen after the first baseline measurement. Guessing a final lines-per-second claim now would violate the project rule that performance is proven by benchmark.

## 7. Operability under growth

- Per-agent quotas.
- Storage retention as the first capacity control.
- Dashboards for agent buffer age, JetStream pending messages, ClickHouse part counts, and ingest rejects.
- A documented upgrade order: backend first when protocol compatibility requires it, then agents.
