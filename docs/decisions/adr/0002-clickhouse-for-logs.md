# ADR 0002: ClickHouse for log storage

Status: Proposed  
Date: 2026-12-19

## Context

The platform must store high volumes of append-only logs and answer time-bounded searches, error-group queries, and incident evidence lookups.

## Decision

Store raw and normalized log events in ClickHouse. Keep mutable workflow state out of ClickHouse.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| PostgreSQL only | Simpler operations, weaker fit for high-volume log scans and compression |
| Elasticsearch / OpenSearch | Strong search, heavier operational footprint than needed for the first self-hosted release |
| Loki | Good log aggregation, less direct fit for the planned SQL analytics and fingerprint tables |
| ClickHouse plus a separate search engine | Extra system before search requirements are measured |

## Consequences

- Schema design must follow ClickHouse key, partition, insert, and TTL constraints.
- `ORDER BY` must be validated before the table holds production data.
- Full-text search quality must be measured. If token indexes are insufficient, revisit search rather than forcing ClickHouse to be Elasticsearch.

## Provenance

Batch insert, TTL, and partitioning guidance follows official ClickHouse documentation and the best-practice rules cited in `docs/architecture/storage-design.md`.
