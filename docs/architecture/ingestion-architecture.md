# Ingestion Architecture

Status: proposed

## 1. Responsibility

Central ingestion authenticates agents, validates batches, makes accepted batches durable, and only then acknowledges them. Parsing, fingerprinting, and incident analysis happen after intake so a slow analyzer cannot block durability.

## 2. Pipeline

```mermaid
flowchart LR
  AG[Agent] -->|mTLS batch| EDGE[Nginx]
  EDGE --> ING[Ingest API]
  ING --> VAL[Auth, size, schema, tenant binding]
  VAL --> IDEM[Batch and event idempotency]
  IDEM --> JS[JetStream LOGS stream]
  JS --> ACK[ACK to agent]
  JS --> NORM[Normalize workers]
  NORM --> FP[Fingerprint workers]
  FP --> CH[(ClickHouse)]
  NORM --> DET[Detection workers]
  DET --> PG[(PostgreSQL incidents)]
```

## 3. Intake contract

`POST /v1/ingest/batches`

The request includes:

- protocol version
- agent ID
- batch ID
- event count and byte size
- events

Validation rejects:

- unknown or revoked agent
- agent and certificate mismatch
- tenant mismatch
- oversized batch
- unsupported schema version
- events whose source IDs are not registered to that agent, after the source inventory handshake

A rejected batch is not ACKed as success. The agent retries or quarantines according to the error class.

## 4. Why JetStream sits behind the ACK

If the ingest API wrote directly to ClickHouse, agent durability would depend on ClickHouse insert latency, merges, and disk pressure. JetStream decouples those failures.

ACK rule:

- Success means the batch is stored in the JetStream file stream.
- ClickHouse insertion is asynchronous.
- If ClickHouse is down, agents can still be acknowledged while JetStream retention and disk limits hold.

This is justified complexity. A direct ClickHouse write is simpler and is the fallback only for a lab prototype, not for the reliability baseline.

## 5. Stream design

Initial streams:

| Stream | Purpose | Storage | Discard |
|---|---|---|---|
| `LOGS` | Accepted raw batches or accepted events | file | `new` |
| `LOGS_DLQ` | Messages that exhausted delivery attempts | file | `new` |
| `AGENT_EVENTS` | Heartbeats and source inventory, if not handled synchronously | file | `new` |

`DiscardNew` is required. JetStream `DiscardOld` silently deletes the oldest messages when a limit is hit. That would acknowledge data to agents and then drop it later, or drop data that workers have not processed. Intake must fail the publish when the stream is full, return 503, and let agents keep their local buffers.

Retention:

- `MaxAge` long enough to cover a ClickHouse outage. Initial proposal: 24 hours, revisited after capacity tests.
- `MaxBytes` sized from measured ingest rate. The number is not guessed into production.
- Replicas: 1 for the first single-node deployment. HA comes later with a JetStream cluster.

## 6. Consumers

Workers use durable pull consumers.

- Ack policy: explicit.
- `MaxAckPending`: bounded, so a slow ClickHouse insert cannot pull unbounded messages into memory.
- `AckWait`: longer than the worst normal batch insert, with in-progress ACKs for slow work.
- `MaxDeliver`: finite.
- Backoff: configured redelivery delay.

JetStream has no built-in dead-letter queue. When max deliveries is exceeded, the server publishes an advisory on `$JS.EVENT.ADVISORY.CONSUMER.MAX_DELIVERIES.<stream>.<consumer>`. A DLQ worker reads the advisory, fetches the message by stream sequence, writes it to `LOGS_DLQ`, and records an operational incident. The original message remains in the stream until retention removes it, so DLQ handling must be monitored.

## 7. Idempotent ingestion

Two layers:

1. Batch idempotency in PostgreSQL: `(agent_id, batch_id)` unique. A repeated batch returns the original ACK.
2. Event idempotency: the normalizer skips an `event_id` already committed for that tenant inside the retention window.

ClickHouse inserts happen only for events that passed the idempotency gate. The raw log table remains MergeTree for query performance. It is not ReplacingMergeTree, because log exploration needs a stable append layout and `ORDER BY` optimized for tenant, time, and service.

The seen-set retention must exceed the maximum agent retry horizon. A late duplicate outside that horizon can be stored twice. Log search collapses by `event_id` when exact uniqueness matters.

## 8. Backpressure to agents

The ingest API returns 429 or 503 when:

- JetStream publish is rejected
- idempotency store is unavailable
- request concurrency limit is reached

Agents treat these as retryable. The platform does not ACK and drop.

Per-agent rate limits protect the platform from one noisy host. Rate limiting delays acceptance. It does not authorize silent loss.

## 9. Source inventory handshake

Agents periodically upload discovered sources. The backend stores them in PostgreSQL. Ingest uses that inventory to bind `source_id` to `server_id` and `tenant_id`. The tenant is taken from the agent identity, never from an untrusted client field alone.

## 10. Failure behavior

| Failure | Intake behavior |
|---|---|
| PostgreSQL down | Do not ACK. Agents buffer. |
| JetStream down | Do not ACK. Agents buffer. |
| ClickHouse down | ACK after JetStream persist. Workers retry. |
| Worker crash | Unacked JetStream messages redeliver. |
| Duplicate batch | Return stored ACK. |
| Poison message | DLQ after max deliveries. |

## 11. Deployment note

The first deployment runs ingest and workers in the same Go binary, with separate internal modules and consumer loops. They can be split into two processes later without changing the agent protocol.
