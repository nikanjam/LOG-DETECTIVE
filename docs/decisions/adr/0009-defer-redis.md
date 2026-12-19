# ADR 0009: Defer Redis

Status: Proposed  
Date: 2026-12-19

## Context

The proposed stack listed Redis as optional. Adding it early would create another stateful service without a measured need.

## Decision

Do not include Redis in the first architecture baseline.

Use PostgreSQL for sessions or token state if needed, JetStream for durable handoff, and ClickHouse for analytical reads.

## Alternatives

| Option | Why it was deferred |
|---|---|
| Redis for rate limits | In-process or Nginx limits are enough for the first deployment |
| Redis for idempotency | PostgreSQL uniqueness is sufficient at batch granularity initially |
| Redis for UI cache | No demonstrated query bottleneck yet |

## Consequences

- Revisit Redis only with a measured problem: distributed rate limiting, hot session load, or an idempotency store that PostgreSQL cannot carry.
- The Compose deployment stays smaller.
