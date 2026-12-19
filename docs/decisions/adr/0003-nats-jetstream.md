# ADR 0003: NATS JetStream for internal transport

Status: Proposed  
Date: 2026-12-19

## Context

Agent acknowledgment should mean the platform has durably accepted a batch. It should not mean ClickHouse has finished inserting and merging that batch.

## Decision

After validation, persist accepted batches to a NATS JetStream file stream, then ACK the agent. Workers consume with explicit durable consumers.

Use `DiscardNew` for log streams. Implement DLQ handling from max-delivery advisories, because JetStream has no built-in dead-letter queue.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| Direct ClickHouse insert in the ingest request | Couples agent durability to ClickHouse latency and outages |
| PostgreSQL as the log queue | Wrong store for high-volume payloads |
| Kafka | Capable, heavier to operate for the first self-hosted deployment |
| In-process Go channels only | Not durable across backend restart |
| Redis streams | Possible, but Redis is otherwise unnecessary and weaker as the system of record for accepted logs |

## Consequences

- One more service in Compose.
- Intake must handle stream-full errors by refusing ACK.
- `DiscardOld` must not be used for accepted log batches.
- A single-node JetStream is acceptable first. Cluster HA is a later step.

## Sources

- https://docs.nats.io/learn/jetstream/acknowledgment
- https://docs.nats.io/learn/jetstream/shaping-the-stream
