# Correlation and Root Cause Analysis

Status: proposed

## 1. Principle

Nearby timestamps do not prove causation. The platform ranks hypotheses from evidence, records confidence, and shows the evidence. An LLM may rewrite a completed analysis into clearer language. It may not declare a root cause from a handful of raw lines.

## 2. Flow

```mermaid
flowchart TD
  E[Normalized events and error groups] --> D[Detection rules]
  D --> I[Open or update incident]
  I --> W[Select time window]
  W --> M[Map service dependencies]
  M --> C[Collect evidence]
  C --> S[Score evidence]
  S --> R[Rank candidate causes]
  R --> X[Write explanation with citations]
  X --> U[Operator review]
  U -->|confirm or reject| I
```

## 3. Correlation types

### Temporal correlation

Find events in a bounded window around a symptom. Temporal correlation produces candidates only. It raises recall and can also raise false positives.

Initial window: a few minutes, rule-specific, not one global constant for every failure.

### Dependency correlation

Use a dependency map for a server or site:

```text
client -> nginx -> php-fpm -> mysql
                 -> redis
host kernel and memory pressure affect all local services
```

The first map is derived from discovery: Nginx upstreams, PHP-FPM pools, local database sockets, and host identity. Operators can correct the map. A missing edge lowers confidence. It does not invent a dependency.

### Pattern correlation

Rules match known combinations:

- Nginx upstream timeout plus PHP-FPM max children
- PHP-FPM errors plus MySQL connection refusal
- application timeouts plus kernel OOM or memory pressure
- mail delivery failure plus Exim or Postfix queue errors

A pattern match is stronger than time proximity alone, and it still needs contradicting-evidence checks.

## 4. Incident detection

An incident opens when a rule's conditions are met with enough evidence, or when an operator opens one manually.

Detection inputs:

- error-group rate change
- severity threshold
- multi-source pattern
- agent or source health failure

Flapping control:

- group repeated firings into one open incident
- require a quiet period before auto-close
- record rule ID and rule version on the incident

## 5. Evidence scoring

Each candidate cause receives a score from explicit factors:

| Factor | Effect |
|---|---|
| Direct error from the candidate service | Increases score |
| Dependency edge from symptom to candidate | Increases score |
| Candidate started before the symptom | Increases score |
| Same server or same request path | Increases score |
| Independent corroboration, such as kernel memory pressure | Increases score |
| Candidate absent while symptom present | Decreases score |
| Candidate appears only after the symptom | Decreases score |
| Clock quality is poor | Decreases confidence |
| Collection gap in the window | Decreases confidence |

Scores are stored with the factor breakdown. The UI shows why a cause ranked first.

Confidence bands for the first release:

- `low`: mostly temporal
- `medium`: temporal plus dependency or repeated pattern
- `high`: pattern, dependency, ordering, and corroboration, with no strong contradiction

`high` still means likely, not proven.

## 6. Explanation

The explanation lists:

- symptom
- ranked causes
- evidence event IDs
- missing evidence
- collection gaps
- rule versions

If an LLM is added, its input is this structured analysis. Its output is labeled as assisted explanation. If the model output cites evidence that is not in the bundle, the platform discards that sentence.

## 7. Example

Symptom: site unavailable, Nginx upstream timeout.

Evidence:

1. Nginx upstream timeout, parsed and fingerprinted.
2. PHP-FPM max-children message on the same server, shortly before the timeouts.
3. Kernel memory pressure message in the same window.
4. Optional later signal: host memory metric if metric collection is added.

Ranking:

- PHP-FPM saturation is a strong candidate if the upstream points at that pool and the errors precede the timeouts.
- Memory pressure is a candidate upstream of PHP-FPM if the kernel evidence is present and ordered correctly.
- Nginx itself ranks lower if it only reports the timeout and has no local listen or config error.

The incident page links each item to the raw log, server, and source.

## 8. False-positive controls

- Do not open a high-severity incident from one noisy informational pattern.
- Require rule-specific minimum counts or durations.
- Include contradicting evidence.
- Let operators mark a cause wrong. Store that feedback for rule review. Do not silently retrain a model in the first release.
- Show collection gaps so missing logs are not interpreted as missing failures.

## 9. Metrics prerequisite

The motivating example includes rising RAM usage. Log collection alone may not prove a memory rise. Phase 5 can add a narrow host-signal collector for memory, disk, and load. Until that exists, RCA must say when a metric was not observed. Logs remain the first evidence source.

## 10. Tests

- Replay a fixture timeline and assert ranking and evidence IDs.
- A timeline with coincidental unrelated errors must not produce `high` confidence.
- Clock skew must lower confidence.
- A collection gap must appear in the explanation.
- LLM output, when enabled, must be rejected if it cites unknown evidence.
