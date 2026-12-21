# ADR 0007: At-least-once delivery

Status: Accepted  
Date: 2026-12-19

## Context

Networks fail, processes crash, and acknowledgments are lost. A log platform must choose a delivery contract it can actually implement.

## Decision

Provide at-least-once delivery from source checkpoint to durable backend intake, with idempotent handling of batch IDs and event IDs.

Do not claim exactly-once delivery. Do not claim zero data loss.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| At-most-once | Loses logs on retry uncertainty |
| Exactly-once across agent, JetStream, and ClickHouse | Not honestly achievable across these failure boundaries without heavy coordination and still not covering source-side rotation loss |
| ACK on receipt before persistence | Loses data on backend crash |

## Consequences

- Duplicates are expected and must be safe.
- Unrecoverable source gaps are recorded when observed.
- Product language in UI and docs must use this contract.

## Guarantee boundary

The guarantee starts after a record is durably buffered on the agent and ends when the backend has durably accepted the batch. It does not cover bytes the source deleted before the agent read them.
