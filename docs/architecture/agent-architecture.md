# Agent Architecture

Status: proposed  
Priority: collection reliability

## 1. Role

The agent is a long-running Linux process. It discovers log sources, reads them without re-reading whole files, survives rotation and restart, stores events durably when the backend is unreachable, and reports its own health.

It is not a remote shell, a general metrics agent, or a plugin host that downloads executable code from the backend.

## 2. Process model

One process, supervised by systemd where available.

Internal modules:

| Module | Responsibility |
|---|---|
| Supervisor | Startup, shutdown, module health, config reload |
| Identity | Local key, certificate, agent ID, protocol version |
| Discovery | Produce and refresh the source inventory |
| Collector supervisor | Start, stop, and reconcile source readers |
| File readers | Incremental reads for regular files |
| Journal reader | Cursor-based systemd journal reads |
| Kmsg reader | Fallback kernel buffer reads |
| Framer | Partial lines and multiline records |
| Redactor | Mask secrets before local persistence |
| Buffer | Durable local queue |
| Checkpoints | Source read positions |
| Sender | Batch, retry, ACK handling |
| Health | Heartbeat, metrics, local status |

```mermaid
flowchart TB
  subgraph agent [Log Detective Agent]
    SUP[Supervisor]
    DISC[Discovery engine]
    CS[Collector supervisor]
    FR[File readers]
    JR[Journal reader]
    KR[Kmsg reader]
    FRAME[Framer and multiline assembler]
    RED[Redactor]
    BUF[(Segment buffer)]
    CK[(SQLite checkpoints and catalog)]
    SEND[Batch sender]
    HLTH[Health reporter]
  end

  SUP --> DISC
  SUP --> CS
  SUP --> SEND
  SUP --> HLTH
  DISC --> CS
  CS --> FR
  CS --> JR
  CS --> KR
  FR --> FRAME
  JR --> FRAME
  KR --> FRAME
  FRAME --> RED
  RED --> BUF
  RED --> CK
  BUF --> SEND
  CK --> SEND
  SEND -->|ACK| BUF
  HLTH --> SEND
```

## 3. Concurrency rules

Go concurrency is used with fixed limits.

- One collector supervisor owns the source set.
- File reads run on a bounded worker pool. The default starting point is `min(32, number of active sources)`, then tuned by benchmark. Hundreds of files must not mean hundreds of busy goroutines spinning on empty reads.
- Each open source has independent state: identity, offset or cursor, partial-line buffer, and status.
- Channels between reader, framer, buffer, and sender are bounded.
- When a downstream channel is full, the reader stops reading. It does not drop the line and continue.
- Journal access uses one goroutine per journal context. The systemd API forbids concurrent use of one `sd_journal` object.
- Discovery runs on an interval and on config change. It does not restart healthy readers.

Unbounded goroutine-per-line designs are rejected.

## 4. Lifecycle

### Startup

1. Load local config and identity from `/var/lib/logdetective/`.
2. Open SQLite and recover the buffer catalog.
3. Replay undelivered segments. Do not re-read sources until checkpoints are loaded.
4. Reconcile checkpoints against current files and journal cursors.
5. Start discovery, collectors, sender, and heartbeat.
6. Resume reading from durable checkpoints.

### Config reload

The agent accepts a signed desired-state document from the backend: source allow/deny, manual paths, redaction rules, buffer limits, and collector toggles. Reload is additive and reconciles readers. It does not execute shell.

### Graceful shutdown

On `SIGTERM`:

1. Stop accepting new discovery changes.
2. Stop readers after the current read batch.
3. Flush framed records into the buffer.
4. Persist checkpoints.
5. Attempt one send cycle within a bounded deadline.
6. Close files and SQLite.

`SIGKILL`, power loss, and kernel panic skip this path. Recovery depends on the last durable buffer write and checkpoint.

## 5. Local filesystem layout

```text
/var/lib/logdetective/
  agent.db                 SQLite: identity refs, sources, checkpoints, buffer catalog
  identity/
    agent.key
    agent.crt
  buffer/
    segment-0000000001.log
    segment-0000000002.log
  tmp/
```

Config may live in `/etc/logdetective/agent.yaml`. Secrets are file-permission restricted to the agent user. The layout is an implementation target, not a claim that these files already exist.

## 6. Resource limits

The agent must expose and enforce:

- Maximum RSS target, measured rather than assumed. Initial engineering budget: stay well below a few hundred MB on a busy host. The exact budget is a benchmark gate, not a marketing number.
- Maximum open files, coordinated with `LimitNOFILE`.
- Maximum buffer bytes and minimum free disk.
- Maximum bytes read per source per cycle, so one hot file cannot starve others.
- Read batch size and fsync group interval.

If the buffer reaches its hard limit, collection pauses and health becomes `degraded_buffer_full`. The agent does not delete undelivered events to make room. See [buffering-and-delivery.md](buffering-and-delivery.md).

## 7. Health

Heartbeat payload, at minimum:

- agent ID, version, protocol version
- hostname, boot ID, uptime
- source counts by status
- read lag per source class
- buffer bytes, oldest undelivered age
- disk free bytes for the data directory
- last successful send time
- dropped or unreadable counters, which should remain zero in normal operation
- last error class

The backend marks an agent stale when heartbeats stop. Stale is an agent-health incident, separate from application incidents.

## 8. Version compatibility

Every request carries:

- `protocol_version`
- `agent_version`
- `schema_version`

The backend supports the current protocol and the previous one. An unsupported agent receives a structured error and keeps buffering. The backend does not ask the agent to run an upgrade command. Upgrade remains an operator action or a separate, explicitly designed mechanism outside this baseline.

## 9. Build and platform

- Primary build: Linux `amd64` and `arm64`.
- Journal support links `libsystemd` through a narrow C interface, isolated from the rest of the agent. A build tag may produce a binary without journal support for non-systemd hosts.
- The agent does not require CGO for file tailing, buffering, or sending.

## 10. Non-goals for the agent MVP

- Parsing every application format on the host.
- Shipping host metrics as a full monitoring system. A small set of host pressure signals may be added later for RCA evidence. That is not part of the first collector.
- Kubernetes API log collection. Container stdout files and runtime logs are a later collector.
- Remote command execution.
