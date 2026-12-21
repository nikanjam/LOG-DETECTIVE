# Architecture Decision Records

| ADR | Title | Status |
|---|---|---|
| [0001](0001-go-for-agent.md) | Go for the agent | Accepted |
| [0002](0002-clickhouse-for-logs.md) | ClickHouse for log storage | Proposed |
| [0003](0003-nats-jetstream.md) | NATS JetStream for internal transport | Proposed |
| [0004](0004-modular-monolith.md) | Modular monolith for the backend | Proposed |
| [0005](0005-journal-api.md) | systemd Journal API for system logs | Accepted |
| [0006](0006-local-buffer.md) | Segmented local buffer with SQLite catalog | Accepted |
| [0007](0007-delivery-guarantees.md) | At-least-once delivery | Accepted |
| [0008](0008-file-identity.md) | File identity beyond path and inode | Accepted |
| [0009](0009-defer-redis.md) | Defer Redis | Proposed |
| [0010](0010-postgresql-control-plane.md) | PostgreSQL for control-plane state | Proposed |
| [0011](0011-no-remote-exec.md) | No remote command execution | Proposed |
| [0012](0012-deterministic-event-ids.md) | Deterministic event IDs | Proposed |

Agent ADRs 0001 and 0005 through 0008 are accepted because the Agent implementation and reliability tests now exercise those decisions. Backend ADRs remain proposed.
