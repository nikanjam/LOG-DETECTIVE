# ADR 0008: File identity beyond path and inode

Status: Proposed  
Date: 2026-12-19

## Context

Tail checkpoints fail when a path is reused, a file is truncated, or an inode number is recycled. Collectors that key state only by path are fragile under rotation.

## Decision

Identify an open file by device, inode, size, and a content fingerprint. Increment a source generation on truncate or replacement. Use path only as the lookup name.

## Alternatives

| Option | Why it was not chosen |
|---|---|
| Path only | Breaks on rename and replacement; this is the weak Alloy/Promtail-style position model |
| Inode only | Inode numbers can be reused after deletion; Fluent Bit's default inode tracking has this class of risk |
| Fingerprint only | More expensive and ambiguous for tiny or empty files; used as a check, not the only live identity |

## Consequences

- Restart reconciliation is more code than a path offset map.
- Empty new files need a defined fingerprint rule.
- Event IDs include generation so offset 0 can occur more than once for one source.

## References

- Vector file source identification notes: https://vector.dev/docs/reference/configuration/sources/file/
- Fluent Bit tail database behavior: https://docs.fluentbit.io/manual/data-pipeline/inputs/tail
