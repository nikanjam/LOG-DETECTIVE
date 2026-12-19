# Processing Pipeline

Status: proposed

## 1. Purpose

After durable intake, the platform turns heterogeneous log records into a stable event model, groups repeated errors, and produces detection signals. Normalization must not destroy the original record.

## 2. Stages

```text
Raw accepted event
    -> Stage 1 Normalization
    -> Stage 2 Fingerprinting
    -> Stage 3 Correlation inputs
    -> Stage 4 Incident detection
    -> Stage 5 Root cause analysis
```

Stages 3 to 5 are specified in [correlation-and-rca.md](correlation-and-rca.md). This document covers stages 1 and 2 and the handoff.

## 3. Stage 1: Normalization

Output follows [event-schema.md](event-schema.md).

Rules:

- Keep `raw_message` unchanged except for redaction already applied.
- Parse known formats with versioned parsers.
- If parsing fails, store the event with `parser_status=failed` and `severity=unknown`. Do not drop it.
- Map severity to the OpenTelemetry severity number ranges where a mapping is defined. Keep the original severity text.
- Preserve source timestamp separately from observed and received timestamps.
- Extract request IDs and trace IDs only when the parser has a defined rule.

Parser examples for the first intelligence phase:

- Nginx access and error
- syslog-style lines
- journal fields already structured by the agent
- PHP-FPM error
- a generic fallback parser

Parser version is stored on the event so a later reparse can be explained.

## 4. Timestamp handling

Each event can carry:

- `timestamp`: source time, if parsed and plausible
- `observed_at`: agent observation time
- `received_at`: backend intake time
- `timestamp_quality`: `parsed`, `missing`, `invalid`, `clock_skew`

A source timestamp far in the future or far in the past relative to `observed_at` is marked `clock_skew` or `invalid`. Correlation then prefers a trusted time basis and records that choice. The raw timestamp text remains available.

## 5. Stage 2: Fingerprinting

Thousands of similar Nginx errors should become one error group.

Raw-message hashing is rejected because request IDs, PIDs, client addresses, and timings make identical failures look unique.

Fingerprint input:

```text
tenant_id
service
parser_type
normalized template
```

Template generation:

1. Start from the parsed message or raw message.
2. Replace variable tokens with typed placeholders: IPv4, IPv6, UUID, integers, hex IDs, quoted strings only when the parser marks them variable.
3. Keep stable error text, status codes that define the failure class, and upstream names when they are part of the failure identity.
4. Hash the template with the service and parser.

The group stores:

- fingerprint
- first seen, last seen
- count
- sample event IDs
- affected servers
- severity

Over-normalization is a real failure mode. Replacing too much text merges unrelated errors. Parser-specific rules are required, and fingerprint changes must be versioned.

## 6. Error groups

Error groups are query models, not a substitute for raw events. An operator must be able to open a group and reach sample raw events, servers, and time range.

Counts can be maintained by an incremental ClickHouse materialized view, because repeated aggregation over append-only inserts is the documented use of incremental materialized views. Raw events remain the source of truth.

## 7. Redaction interaction

Agent redaction happens before local persistence. Backend normalization redacts again for defense in depth. Fingerprints are computed on redacted text so secrets do not become grouping keys.

## 8. Failure handling

- Parser crash or timeout fails the message, not the worker process.
- Repeated failure goes to the DLQ with the raw payload.
- A normalization bug must be replayable from JetStream within retention, or from ClickHouse raw events after they are stored.

## 9. Outputs

| Output | Store |
|---|---|
| Normalized event | ClickHouse |
| Parse failure event | ClickHouse, flagged |
| Error group | ClickHouse aggregate plus PostgreSQL group metadata if workflow state is needed |
| Detection signal | PostgreSQL or an internal queue inside the monolith |
