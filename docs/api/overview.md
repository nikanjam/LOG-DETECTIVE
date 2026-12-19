# API Overview

Status: proposed outline for Phase 1  
Protocol version: `1`

This is the contract shape. It is not an implemented API.

## 1. Surfaces

| Surface | Audience | Auth |
|---|---|---|
| Agent API | Agents | mTLS, enrollment token only for first registration |
| Operator API | UI and automation | User session or personal access token, later |
| Health | Orchestration | Local or internal network |

Base path: `/v1`.

## 2. Agent API

### `POST /v1/agents/enroll`

Body: enrollment token, certificate request, hostname, agent version, protocol version.

Response: agent ID, server ID, certificate, CA chain, initial desired state.

### `POST /v1/agents/heartbeat`

Body: health document described in the agent architecture.

Response: desired-state version, server time.

### `GET /v1/agents/desired-state`

Returns source policy, manual sources, limits, and redaction rules. No commands.

### `PUT /v1/agents/sources`

Uploads the discovered source inventory.

### `POST /v1/ingest/batches`

Uploads one batch. Success means durable intake acceptance.

Response:

```json
{
  "batch_id": "uuid",
  "status": "accepted",
  "accepted_at": "2026-12-19T11:00:01Z"
}
```

Retryable failures use 429 or 503. Permanent validation failures use 400 or 422 and include an error class.

### `POST /v1/agents/renew`

Rotates the client certificate over the current mTLS session.

## 3. Operator API

Initial resources:

- `GET /v1/overview`
- `GET /v1/servers`
- `GET /v1/agents`
- `POST /v1/agents/{id}/revoke`
- `GET /v1/sources`
- `GET /v1/logs`
- `GET /v1/error-groups`
- `GET /v1/incidents`
- `GET /v1/incidents/{id}`
- `GET /v1/incidents/{id}/timeline`
- `GET /v1/rules`
- `GET /v1/audit-logs`

`GET /v1/logs` requires a time range and applies tenant scope from the session. It supports filters for server, service, severity, source, and text. Pagination is cursor-based.

Incident detail returns evidence links to event IDs, servers, and sources.

## 4. Compatibility

- Requests send `X-LogDetective-Protocol`.
- The backend accepts protocol 1 and, after a later revision, protocol 1 and 2.
- Unsupported protocol returns 409 with the supported range.
- Agents that receive 409 keep buffering and surface the error.

## 5. Errors

Error body:

```json
{
  "error": {
    "code": "batch_too_large",
    "message": "batch exceeds configured limit",
    "retryable": false
  }
}
```

## 6. Not in version 1

- Remote command execution
- Raw ClickHouse query access for browsers
- Cross-tenant admin APIs without an explicit later design
