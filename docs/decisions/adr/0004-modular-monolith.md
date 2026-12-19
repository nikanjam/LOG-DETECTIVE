# ADR 0004: Modular monolith for the backend

Status: Proposed  
Date: 2026-12-19

## Context

The platform needs ingestion, storage access, query APIs, detection, and incident workflow. Splitting those into many services now would add deployment and consistency cost before any bottleneck is measured.

## Decision

Build one Go backend codebase with internal modules. Run it as one process first. Split a worker process only if ingest latency or failure isolation requires it.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| Microservices per pipeline stage | Premature operational complexity |
| Separate language per component | Slows delivery and shared schema work |
| Serverless functions | Poor fit for durable consumers and local self-hosting |

## Consequences

- Module boundaries still matter: ingest, normalize, detect, query, identity.
- Shared database access must not become an unstructured tangle.
- The agent protocol stays independent of internal process layout.
