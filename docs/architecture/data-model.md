# Control-Plane Data Model

Status: proposed  
Store: PostgreSQL

Analytical log rows are specified in [storage-design.md](storage-design.md). This document covers transactional entities.

## 1. Entities

```mermaid
erDiagram
  TENANT ||--o{ USER : has
  TENANT ||--o{ SERVER : owns
  TENANT ||--o{ ENROLLMENT_TOKEN : issues
  SERVER ||--o{ AGENT : hosts
  AGENT ||--o{ SOURCE : reports
  SERVER ||--o{ SOURCE : contains
  TENANT ||--o{ INCIDENT : owns
  INCIDENT ||--o{ INCIDENT_EVIDENCE : cites
  TENANT ||--o{ RULE : defines
  TENANT ||--o{ AUDIT_LOG : records
  USER ||--o{ USER_ROLE : assigned
  ROLE ||--o{ USER_ROLE : grants
```

## 2. Tables

### tenants

- `id`
- `name`
- `status`
- `created_at`

### users

- `id`
- `tenant_id`
- `email`
- `password_hash` or external identity subject
- `status`
- `created_at`

### roles and user_roles

Initial roles: `owner`, `admin`, `operator`, `viewer`.

### servers

- `id`
- `tenant_id`
- `hostname`
- `machine_id` if available
- `distribution`
- `status`
- `last_seen_at`

### agents

- `id`
- `tenant_id`
- `server_id`
- `version`
- `protocol_version`
- `cert_fingerprint`
- `status`: `pending`, `active`, `revoked`, `stale`
- `enrolled_at`
- `last_heartbeat_at`
- `revoked_at`

### enrollment_tokens

- `id`
- `tenant_id`
- `token_hash`
- `expires_at`
- `used_at`
- `created_by`

Raw enrollment tokens are not stored.

### sources

- `id`
- `tenant_id`
- `server_id`
- `agent_id`
- `source_type`
- `service`
- `path`
- `detection_method`
- `parser_type`
- `collection_status`
- `access_status`
- `last_success_at`
- `cursor_summary`
- `updated_at`

The authoritative fine-grained cursor stays on the agent. The backend stores a summary for operators.

### ingest_batches

- `agent_id`
- `batch_id`
- `accepted_at`
- `event_count`
- `status`

Unique `(agent_id, batch_id)`.

### incidents

- `id`
- `tenant_id`
- `title`
- `status`
- `severity`
- `opened_at`
- `closed_at`
- `confidence`
- `summary`

### incident_evidence

- `incident_id`
- `event_id`
- `server_id`
- `source_id`
- `role`: `symptom`, `supporting`, `contradicting`
- `weight`

### rules

- `id`
- `tenant_id`
- `name`
- `version`
- `enabled`
- `definition`
- `updated_at`

### audit_logs

- `id`
- `tenant_id`
- `actor_id`
- `action`
- `target_type`
- `target_id`
- `created_at`
- `metadata`

Audit logs are append-only from the application path.

## 3. Isolation

Every tenant-owned table includes `tenant_id`. Queries from the API always constrain by the authenticated tenant. ClickHouse queries do the same. A missing tenant predicate is a release blocker.

## 4. Retention of control data

Incidents, audit logs, and agent history are retained longer than raw logs. Raw-log expiry must not delete the incident evidence references without preserving a snapshot of the cited message excerpt and identifiers. The excerpt is stored on `incident_evidence` so an incident remains explainable after raw TTL.
