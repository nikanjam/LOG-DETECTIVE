# ADR 0012: Deterministic event IDs

Status: Proposed  
Date: 2026-12-19

## Context

Crash recovery re-reads records whose checkpoints did not commit. Retries resend batches whose ACKs were lost. Random IDs would turn those safe retries into duplicate logical events.

## Decision

Compute `event_id` from agent, source, generation, position, and raw record hash.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| Random UUID at read time | Re-read after crash creates a new identity |
| Hash of raw message only | Identical lines in different places collide |
| Backend-assigned ID only | Agent cannot recognize its own retry identity before ACK |

## Consequences

- Position and generation must be stable across restart.
- Redaction must happen before hashing if the stored raw message is the redacted form. The ID must be computed from the same bytes that are buffered.
- Two genuinely identical records at different offsets remain distinct.
