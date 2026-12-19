# Log Detective

Distributed log intelligence and root-cause analysis for Linux servers.

Log Detective collects logs from many hosts, keeps collection reliable across rotation, restarts, and network loss, and correlates evidence so operators can investigate incidents without manually comparing files over SSH.

This repository currently contains the architecture baseline. Implementation starts only after this design is reviewed.

## Start here

- [Architecture overview](docs/architecture/overview.md)
- [Roadmap](docs/roadmap.md)
- [Open decisions](docs/open-questions.md)
- [Architecture decision records](docs/decisions/adr/README.md)
- [Risk analysis](docs/architecture/risk-analysis.md)

## Design priority

Collection reliability comes before feature breadth. The agent is intentionally narrower than a general observability pipeline, and the delivery contract is at-least-once with idempotent ingestion. The design does not claim zero data loss or exactly-once delivery.

## Repository status

| Area | Status |
|---|---|
| Product code | Not started |
| Architecture docs | Present under `docs/` |
| Remote history | Architecture baseline on `main` |

GitHub: https://github.com/nikanjam/LOG-DETECTIVE
