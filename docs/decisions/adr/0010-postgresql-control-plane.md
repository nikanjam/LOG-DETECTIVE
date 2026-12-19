# ADR 0010: PostgreSQL for control-plane state

Status: Proposed  
Date: 2026-12-19

## Context

Agents, certificates, users, roles, incidents, rules, and audit logs need transactions, uniqueness, and updates.

## Decision

Store control-plane state in PostgreSQL.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| ClickHouse for everything | Poor fit for frequent updates, uniqueness, and transactional enrollment |
| SQLite on the server | Acceptable for a lab, weak for concurrent API writers and production backup practice |
| etcd | Good for coordination, not for product relational data |

## Consequences

- PostgreSQL availability becomes part of ingest ACK, because batch idempotency lives there.
- Backups and migrations are required before production use.
- Incident evidence snapshots live here so they survive raw-log TTL.
