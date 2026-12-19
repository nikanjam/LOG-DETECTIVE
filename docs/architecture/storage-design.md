# Storage Design

Status: proposed

## Workload summary

- Workload: observability logs, with incident metadata in PostgreSQL
- Latency target: interactive search over recent windows; ingest durability before search freshness
- Data shape: high-volume append-only events, plus mutable control-plane state
- Primary query patterns: tenant plus time range, then server, service, severity, fingerprint, and text search
- Operational constraints: retention must be cheap; duplicates from at-least-once delivery must be tolerable; control-plane updates must not use ClickHouse mutations

## Rules checked

Schema and ingest recommendations below follow the ClickHouse best-practice rules:

- `schema-pk-plan-before-creation`
- `schema-pk-cardinality-order`
- `schema-pk-prioritize-filters`
- `schema-pk-filter-on-orderby`
- `schema-types-native-types`
- `schema-types-minimize-bitwidth`
- `schema-types-lowcardinality`
- `schema-types-avoid-nullable`
- `schema-types-enum`
- `schema-partition-lifecycle`
- `schema-partition-low-cardinality`
- `schema-partition-query-tradeoffs`
- `schema-json-when-to-use`
- `insert-batch-size`
- `insert-async-small-batches`
- `insert-format-native`
- `insert-mutation-avoid-update`
- `insert-mutation-avoid-delete`
- `insert-optimize-avoid-final`
- `query-index-skipping-indices`
- `query-mv-incremental`

Architecture decisions also follow:

- `decision-ingestion-strategy`
- `decision-partitioning-timeseries`
- `decision-late-arriving-upserts`
- `decision-real-time-preaggregation`
- `decision-join-enrichment`

Provenance labels used here: `official`, `derived`, `field`.

## 1. Split of stores

PostgreSQL holds mutable relational state: tenants, users, agents, sources, rules, incidents, audit logs, batch idempotency.

ClickHouse holds immutable or append-only analytical data: raw and normalized events, error-group aggregates, and later time-series analytics.

Redis is not required for this split.

## 2. ClickHouse ingestion path

**What.** Workers batch inserts into ClickHouse. Target 10,000 to 100,000 rows per insert when volume allows. Use the native protocol from Go. If a worker sometimes has smaller batches, server-side async insert may be enabled only with `wait_for_async_insert=1`.

**Why.** Per `insert-batch-size`, small inserts create too many parts. Per `insert-async-small-batches`, async insert is a fallback for small batches, and waiting for the flush is required for durability. Per `decision-ingestion-strategy`, an upstream broker is appropriate when replay and decoupling matter. Category for the broker: `field`, supported by the product reliability requirement. Category for batch size: `official`.

**Validation.** Measure rows per insert, part creation rate, and insert latency. Reject a design that inserts one event at a time.

## 3. Events table

Query patterns that the key must serve:

1. Almost every query filters `tenant_id` and a time range.
2. Many queries also filter `service`, `server_id`, or `severity`.
3. Incident views filter tenant, server, and a narrow time window.
4. Point lookup by `event_id` is less frequent and can use a skipping index.

Per `schema-pk-prioritize-filters`, `tenant_id` leads because every query is tenant-scoped. Per `schema-pk-cardinality-order`, lower-cardinality columns lead. `tenant_id` is first for isolation even when a deployment has few tenants, because the filter is mandatory. `service` and `severity` are low cardinality relative to `event_id`. Timestamp supports the range filter after the prefix. This ordering is a deliberate compromise: the official ClickStack logs key starts with a time bucket because those queries are time-first across services. Log Detective queries are tenant-first. The key must be validated with `EXPLAIN indexes = 1` on real query samples before the table is frozen. Per `schema-pk-plan-before-creation`, `ORDER BY` cannot be changed later without a table rewrite.

```sql
CREATE TABLE log_events
(
    tenant_id UUID,
    service LowCardinality(String),
    severity LowCardinality(String),
    timestamp DateTime64(3, 'UTC') CODEC(Delta, ZSTD(1)),
    observed_at DateTime64(3, 'UTC') CODEC(Delta, ZSTD(1)),
    received_at DateTime64(3, 'UTC') CODEC(Delta, ZSTD(1)),
    server_id UUID,
    agent_id UUID,
    source_id UUID,
    event_id FixedString(64),
    hostname LowCardinality(String),
    source_type LowCardinality(String),
    severity_number UInt8,
    message String CODEC(ZSTD(3)),
    raw_message String CODEC(ZSTD(3)),
    process_id UInt32,
    request_id String,
    trace_id String,
    parser_type LowCardinality(String),
    parser_version LowCardinality(String),
    parser_status LowCardinality(String),
    timestamp_quality LowCardinality(String),
    boot_id String,
    labels Map(LowCardinality(String), String),
    attributes Map(String, String),
    INDEX idx_event_id event_id TYPE bloom_filter GRANULARITY 4,
    INDEX idx_server_id server_id TYPE bloom_filter GRANULARITY 4,
    INDEX idx_message message TYPE tokenbf_v1(32768, 3, 0) GRANULARITY 4
)
ENGINE = MergeTree
PARTITION BY toDate(timestamp)
ORDER BY (tenant_id, service, severity, timestamp, server_id)
TTL toDateTime(timestamp) + INTERVAL 30 DAY
SETTINGS ttl_only_drop_parts = 1;
```

Notes:

- Types follow `schema-types-native-types` and `schema-types-minimize-bitwidth`. `severity_number` is `UInt8`.
- Repeated strings use `LowCardinality` per `schema-types-lowcardinality`. `hostname` must be revisited if a tenant exceeds roughly 10,000 hosts.
- Nullable columns are avoided per `schema-types-avoid-nullable`. Unknown process ID is `0`. Unknown timestamp uses a sentinel only together with `timestamp_quality`.
- `severity` stays `LowCardinality(String)` rather than `Enum8` because new severity texts can appear. Enum remains appropriate for closed workflow states in PostgreSQL, per `schema-types-enum`.
- Dynamic parser fields use `Map`, not hundreds of sparse columns. Per `schema-json-when-to-use`, typed columns are preferred for known fields. A JSON column can be added later for truly unstable payloads.
- `event_id` and `server_id` are not leading key columns, so bloom filters are secondary aids per `query-index-skipping-indices`. They must be tested, not assumed.
- Text search starts with a token bloom filter. Official ClickStack schemas use newer text indexes. If the deployed ClickHouse version supports them, evaluate a text index on `message` before relying on `LIKE`.

`timestamp` is the partition and TTL basis. Events with unusable source time are stored with `timestamp = observed_at` and `timestamp_quality != parsed`, so retention still works.

## 4. Partitioning and retention

**What.** Partition by day, TTL aligned to whole days, `ttl_only_drop_parts = 1`.

**Why.** Per `schema-partition-lifecycle` and `decision-partitioning-timeseries`, partitioning is for lifecycle operations. Official observability docs partition logs by day and recommend `ttl_only_drop_parts = 1`. Per `schema-partition-low-cardinality`, daily partitions are acceptable only while the retained day count stays bounded. A 30-day default keeps about 30 active partitions. A multi-year retention would need monthly partitions and a table migration plan.

Per `schema-partition-start-without`, partitioning can wait when lifecycle needs are unclear. They are clear here, so daily partitions are part of the baseline.

Per `schema-partition-query-tradeoffs`, queries should include a time range so partition pruning applies.

**Validation.** Count active partitions, confirm TTL drops whole parts, and run `EXPLAIN` on the main explorer query.

Default retention of 30 days is an assumption. Operators need a setting. Longer retention is a capacity decision.

## 5. Mutations

Raw events are append-only. Incident state lives in PostgreSQL. Per `insert-mutation-avoid-update` and `insert-mutation-avoid-delete`, the platform does not use `ALTER TABLE UPDATE` or `ALTER TABLE DELETE` for routine workflows. Retention uses TTL and, if needed, `DROP PARTITION`. Per `insert-optimize-avoid-final`, background merges are left alone.

Late duplicates are handled by idempotent insert before ClickHouse, not by rewriting parts. Per `decision-late-arriving-upserts`, append-only event storage is the right model.

## 6. Error groups and rollups

**What.** Keep raw events. Add an incremental materialized view for per-minute counts by tenant, service, severity, and fingerprint.

**Why.** Per `query-mv-incremental` and `decision-real-time-preaggregation`, repeated dashboard aggregations should not scan raw rows every time. Ad hoc investigation still reads raw events.

Example target:

```sql
CREATE TABLE error_group_minutely
(
    tenant_id UUID,
    service LowCardinality(String),
    fingerprint FixedString(64),
    minute DateTime('UTC'),
    events AggregateFunction(count),
    servers AggregateFunction(uniq, UUID)
)
ENGINE = AggregatingMergeTree
PARTITION BY toDate(minute)
ORDER BY (tenant_id, service, minute, fingerprint);
```

Fingerprint can be added to `log_events` after the fingerprinting stage, or stored in a sibling table keyed for group queries. The sibling table is preferable if fingerprinting is asynchronous and raw ingest should not wait.

## 7. Enrichment

Server hostname and tenant display names change rarely. Per `decision-join-enrichment`, repeated enrichment should not depend on large runtime joins. The event row already carries `hostname` and IDs. UI joins to PostgreSQL happen for incident pages, not for every log scan.

## 8. Compression

Use ClickHouse default compression plus `ZSTD` on large strings and `Delta` on timestamps, matching official observability schema practice. Compression ratios must be measured on real logs.

## 9. PostgreSQL notes

- Use transactions for enrollment, revocation, incident state, and batch idempotency.
- Index `(tenant_id, last_heartbeat_at)` on agents and `(tenant_id, opened_at)` on incidents.
- Keep audit logs append-only.
- Back up PostgreSQL independently of ClickHouse. Losing PostgreSQL loses identity and incidents even if raw logs survive.

## 10. Capacity stance

Do not publish a ClickHouse sizing formula as fact before a load test. The first benchmark records ingest rows per second, bytes on disk per million events, query latency for the explorer, and part counts. Scaling actions are in [scalability.md](scalability.md).
