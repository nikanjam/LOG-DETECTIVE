# Reliability Test Results

Date: 2026-12-21  
Host: `sre-05`, Linux 7.0.0-48-generic, Intel Core i5-10500T, ext4  
Branch: `feature/agent-mvp`

## Executed

| Command | Result |
|---|---|
| `gofmt -l .` | No files listed |
| `go vet ./...` | Passed |
| `go test ./...` | Passed |
| `go test -race ./...` | Passed after journal tail fix |
| `CGO_ENABLED=0 go test ./...` | Passed |
| `go test ./test/reliability` short outage, 3 seconds | Passed |
| `LOGDETECTIVE_SOAK=1` 10-minute outage, first run | Failed on code from before the segment-index fix: 4040 of 59800 events delivered within the 30s recovery wait |
| `LOGDETECTIVE_SOAK=1` 10-minute outage, rerun on current code | Stopped by user request before completion. Not a pass. |

## Accounting checks that passed

- Rotation under load with exact unique backend count
- Copytruncate and recreate
- Short network outage: no delivery during outage, full unique delivery after recovery
- Crash via SIGKILL after partial collection, then restart to 50 unique events
- Disk-low refusal did not advance the file checkpoint
- Buffer-full kept the undelivered record
- Hot source did not prevent quiet sources from being delivered
- High-throughput accounting at the generator loops named 1000, 5000, and 10000 events/sec

The named high-throughput loops used `time.Sleep` per event, so they prove accounting, not that the generator actually reached those rates. The measured sustained run is in [load-test-results.md](load-test-results.md).

## Not completed

The required 10-minute outage on the current code was interrupted. Phase 2 acceptance criterion 17 is therefore open.
