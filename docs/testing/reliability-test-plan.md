# Reliability Test Plan

## Goals

Prove event accounting, rotation drain, fail-closed buffer reads, checkpoint ordering, and restart behavior. A test that only shows the process stayed up is not sufficient.

## Suites

| Suite | Location | What it checks |
|---|---|---|
| Unit | `internal/...` | Framing, rotation generations, buffer corruption, Nginx comments, journal cursor, path escape |
| Integration | `test/integration` | Agent collects a file and delivers to the fake backend |
| Reliability | `test/reliability` | Rotation under load, crash, outage, disk refusal, fairness, throughput accounting |
| Soak | `LOGDETECTIVE_SOAK=1` | At least 10 minutes of backend outage, then recovery |
| Measurement | `LOGDETECTIVE_MEASURE=1` | Burst and sustained rate, recorded from the actual run |
| Load | `test/load` | File read plus buffer append benchmark |

## Commands

```bash
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
CGO_ENABLED=0 go test ./...
CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build ./cmd/logdetective-agent
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./cmd/logdetective-agent
LOGDETECTIVE_SOAK=1 go test ./test/reliability -run TestNetworkOutageBuffersThenDelivers -count=1 -timeout 20m
LOGDETECTIVE_MEASURE=1 go test ./test/reliability -run 'TestMeasureBurstThroughput|TestSustainedTenThousandPerSecond' -count=1
go test ./test/load -bench=. -benchmem -count=3
```

The default package test runs a 3 second outage. The 10 minute outage is a separate required soak, not a silent skip of a failure.

## Privileged or environment-specific checks

- Live journal read requires a readable systemd journal and `logger`.
- `nginx -T` requires a local Nginx binary.
- Filling a filesystem to ENOSPC is not part of the unprivileged CI suite.
