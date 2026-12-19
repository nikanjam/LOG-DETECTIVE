# ADR 0011: No remote command execution

Status: Proposed  
Date: 2026-12-19

## Context

A central server that can run commands on every agent is a high-value attack path. The product needs configuration updates, not a remote shell.

## Decision

The backend may publish signed or mTLS-protected desired state. The agent never executes backend-supplied commands, scripts, or arbitrary path reads.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| Remote shell for diagnostics | Too much privilege for the collection agent |
| Backend-triggered package upgrade command | Useful later, but must be a separate, explicit, signed mechanism if it is ever added |
| Plugin download and execute | Same risk as remote code execution |

## Consequences

- Upgrades stay an operator or installer action in the first releases.
- Discovery helpers, if any, are fixed local code paths.
- Security review can treat command execution as out of protocol.
