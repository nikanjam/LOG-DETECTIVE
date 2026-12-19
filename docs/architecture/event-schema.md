# Event Schema

Status: proposed  
Schema version: `1`

## 1. Principles

- The raw record remains recoverable.
- Identity fields are assigned by trusted components, not copied blindly from the agent payload.
- Timestamps follow the OpenTelemetry logs distinction between source time and observation time, without requiring the whole platform to speak OTLP in version 1.
- Missing optional values use empty defaults in analytical storage. Semantic absence is represented by quality flags where needed.

## 2. Canonical fields

| Field | Owner | Notes |
|---|---|---|
| `tenant_id` | Backend, from agent identity | Never trusted from the payload alone |
| `server_id` | Backend | Bound to the registered agent |
| `agent_id` | Agent identity | |
| `source_id` | Agent, validated against inventory | |
| `event_id` | Agent, deterministic | Idempotency key |
| `batch_id` | Agent | Delivery idempotency |
| `timestamp` | Parser | Source time, nullable in API, defaulted in ClickHouse with quality flag |
| `observed_at` | Agent | Collection time |
| `received_at` | Backend | Intake time |
| `hostname` | Agent | |
| `boot_id` | Agent | Useful for journal and reboot boundaries |
| `service` | Discovery | |
| `source_type` | Discovery | `file`, `journal`, `kmsg` |
| `severity` | Parser | Normalized text |
| `severity_number` | Parser | OpenTelemetry-compatible number, 0 if unknown |
| `message` | Parser | Normalized or redacted display message |
| `raw_message` | Agent | Original collected record after redaction |
| `process_id` | Parser or journal | 0 if unknown |
| `request_id` | Parser | Empty if absent |
| `trace_id` | Parser | Empty if absent |
| `parser_type` | Discovery hint, confirmed by backend | |
| `parser_version` | Backend | |
| `parser_status` | Backend | `ok`, `partial`, `failed` |
| `timestamp_quality` | Backend | `parsed`, `missing`, `invalid`, `clock_skew` |
| `labels` | Agent and backend | Low-cardinality operational labels |
| `attributes` | Parser | Structured extracted fields |
| `redaction_applied` | Agent or backend | |
| `schema_version` | Producer | |

## 3. Agent envelope

The agent does not need to populate every backend field. The minimum agent event is:

```json
{
  "event_id": "hex",
  "source_id": "src_...",
  "source_generation": 3,
  "observed_at": "2026-12-19T11:00:00.000Z",
  "raw_message": "....",
  "file": {
    "path": "/var/log/nginx/error.log",
    "device": 2049,
    "inode": 123456,
    "start_offset": 98122,
    "end_offset": 98240
  },
  "journal_cursor": "",
  "kmsg_sequence": 0
}
```

File, journal, and kmsg identity are mutually exclusive for a given event.

## 4. Event ID

```text
sha256(
  agent_id + "\n" +
  source_id + "\n" +
  source_generation + "\n" +
  identity_position + "\n" +
  sha256(raw_message)
)
```

`identity_position` is the file start offset, journal cursor, or kmsg sequence. `source_generation` increments when a file is truncated or replaced so a new file at offset 0 does not reuse old IDs.

## 5. Compatibility

- Additive fields are allowed within a schema version.
- Removing or changing the meaning of a field requires a new schema version.
- The backend accepts the current and previous schema versions.
- Unknown fields are stored in `attributes` or ignored with a metric. They do not fail the whole batch unless the envelope is invalid.

## 6. Size limits

Initial limits, to be confirmed by test:

- maximum raw record: 256 KiB
- maximum events per batch: 1000
- maximum batch bytes: 4 MiB

Oversized records are split or rejected as a single-event quarantine, with an operational event. They are not silently truncated without a flag.
