# Security Architecture

Status: proposed  
Security is part of the first design, not a final hardening pass.

## 1. Goals

- Only enrolled agents can submit logs.
- One tenant cannot read another tenant's data.
- The agent cannot be turned into a remote command runner.
- Secrets in logs are masked before they are stored.
- Operators can revoke an agent and audit sensitive actions.

## 2. Agent identity

Enrollment:

1. An operator creates a short-lived enrollment token.
2. The agent generates a local private key.
3. The agent presents the token and a certificate request over TLS.
4. The backend binds the issued certificate to `tenant_id`, `server_id`, and `agent_id`.
5. The enrollment token is single-use and stored only as a hash.

Ongoing traffic uses mTLS. The backend maps the client certificate to the agent record. A revoked agent is rejected even if the certificate has not yet expired.

Token or certificate rotation:

- Certificates are short-lived relative to server lifetime.
- The agent renews over the existing mTLS channel before expiry.
- Rotation is audited.
- Compromise response is revocation, not a shared global agent password.

## 3. Transport

- External agent and user traffic terminates TLS at Nginx or directly at the Go service.
- Agent ingest requires mTLS.
- Browser sessions use HTTPS and secure cookies.
- Internal Compose networks are not treated as a trust boundary for agent identity.

## 4. No remote execution

The backend may send desired state:

- sources to include or exclude
- manual paths
- redaction rules
- buffer limits
- feature flags

The backend must not send shell commands, scripts, or arbitrary file reads outside the source allow policy. The agent ignores unknown action types.

## 5. Least privilege

The agent runs as user `logdetective`.

Read access is granted by:

- group membership such as `systemd-journal` and `adm` where those groups already own the logs
- POSIX ACLs on specific log and config paths
- optional `CAP_SYSLOG` for `/dev/kmsg` when journal access is unavailable and `dmesg_restrict=1`

The long-running process does not require root. Installation may need a one-time privileged step to create the user, directories, and ACLs.

The agent can read logs. That is already sensitive. File allow roots and deny lists reduce accidental collection of private keys, shell history, and application secrets that are not logs.

## 6. Authorization

RBAC roles:

| Role | Access |
|---|---|
| viewer | Read dashboards, logs, incidents |
| operator | Viewer rights plus incident workflow and source notes |
| admin | Agent enrollment, revocation, rules, retention |
| owner | Admin rights plus user and tenant settings |

Every API query is scoped by tenant. ClickHouse queries include `tenant_id` from the session, not from a client-supplied override.

## 7. Redaction

Redaction runs on the agent before the local buffer write, and again on the backend.

Initial patterns:

- password and passwd fields
- authorization bearer tokens
- session cookies
- private keys
- URL credentials

Redaction replaces the secret with a stable marker so fingerprints still group. The original secret is not retained.

Redaction is incomplete by nature. Operators can add patterns. The product must not claim that all sensitive data is removed.

## 8. Rate limits and abuse

- Per-agent ingest rate and batch size limits
- Enrollment rate limits
- Login rate limits
- Maximum sources per agent

Limits delay or reject requests. They do not delete already accepted data.

## 9. Audit

Audit at least:

- login success and failure
- enrollment and revocation
- role changes
- retention changes
- rule changes
- manual source changes
- incident status changes

Audit records include actor, tenant, action, target, and time.

## 10. Data protection

- Disk encryption remains a host responsibility, and the install guide should recommend it for `/var/lib/logdetective` and database volumes.
- Backups of PostgreSQL and ClickHouse are access-controlled.
- Support bundles from the agent exclude private keys and redact config secrets.

## 11. Supply and update

Agent binaries should be checksummed and signed before production distribution. The first implementation milestone can ship unsigned local builds, but production install must not depend on fetching an unverified script that pipes to a shell without checksums.

## 12. Security tests before production

- Revoked certificate cannot ingest.
- Agent A cannot submit `server_id` of agent B.
- Tenant A cannot query tenant B logs by changing an ID.
- Unknown desired-state action is ignored.
- Redaction fixtures for tokens and passwords.
- Enrollment token reuse fails.
- Path allow-root escape via symlink is rejected.
