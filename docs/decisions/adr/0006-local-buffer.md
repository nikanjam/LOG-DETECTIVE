# ADR 0006: Segmented local buffer with SQLite catalog

Status: Proposed  
Date: 2026-12-19

## Context

The agent must survive backend outages, process crashes, and restarts without keeping the only copy of events in memory. The hot path is sequential and can reach thousands of records per second on one host.

## Decision

- Store event payloads in append-only segment files with length and CRC.
- Store catalog, checkpoints, and source inventory in SQLite.
- Group-commit segment fsyncs.
- Advance checkpoints only after the matching events are durable.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| Memory queue | Data loss on crash |
| SQLite row per event | Simpler, but heavier write amplification on the hot path; kept as a fallback if segment implementation slips and benchmarks show SQLite is sufficient |
| bbolt for events | Durable and simple, single-writer commit cost is a poor default for the event firehose |
| Badger or Pebble | More background compaction and memory than the agent needs |
| Ship immediately with no disk buffer | Fails the outage requirement |

## Consequences

- Recovery must scan segments and tolerate a torn trailing record.
- SQLite WAL must be checkpointed.
- Buffer limits pause collection rather than deleting undelivered data.
- The choice must be confirmed by a crash and throughput benchmark in Phase 2.

## Open implementation note

If the first benchmark shows that batched SQLite writes meet the durability and rate target with simpler code, revisiting this ADR is allowed. Reliability stays mandatory either way.
