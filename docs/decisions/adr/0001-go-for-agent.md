# ADR 0001: Go for the agent

Status: Accepted  
Date: 2026-12-19

## Context

The agent must run on many Linux servers, tail many files, enforce bounded concurrency, persist state, and speak mTLS. It must be easy to install as one binary.

## Decision

Implement the agent in Go.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| Rust | Strong performance and safety, higher implementation cost for this team and for rapid collector iteration |
| C | More manual memory and lifecycle risk in a long-running collector |
| Python | Runtime footprint and packaging are a poor fit for a host agent |
| Reuse Fluent Bit, Vector, or Alloy as the agent | Faster collection, but discovery, identity, local policy, and product protocol would still need a control layer, and those collectors optimize for shipping rather than this product's investigation model |

## Consequences

- Static or mostly static Linux binaries are practical.
- Journal access still needs a narrow `libsystemd` boundary.
- Concurrency limits must be explicit. Go makes unbounded goroutines easy, and the design forbids that.

## Notes

Existing collectors remain references for tailing behavior. They are not copied wholesale. Alloy path-keyed positions and copytruncate loss are examples of behavior this agent must handle more strictly.
