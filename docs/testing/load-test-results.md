# Load Test Results

Date: 2026-12-21

## Environment

- Host: `sre-05`
- OS: Linux 7.0.0-48-generic x86_64
- CPU: Intel Core i5-10500T, 6 cores, 12 threads, 2.30 GHz
- Memory: 22 GiB
- Filesystem: ext4 on `/dev/nvme0n1p2`
- Go: 1.26.8
- Event size in the sustained run: `evt-000000\n` style lines, 11 bytes before framing overhead
- Agent path: in-process reliability test with fake HTTPS backend, reconcile 200 ms, batch size 500, fsync after each persisted read cycle

## Measured runs

### File read plus buffer append benchmark

```text
BenchmarkFileReadAndBuffer-12  66366  19772 ns/op  50596 events/s  4963 B/op  41 allocs/op
BenchmarkFileReadAndBuffer-12  66433  19382 ns/op  51617 events/s  4965 B/op  41 allocs/op
BenchmarkFileReadAndBuffer-12  59882  18084 ns/op  55317 events/s  4855 B/op  41 allocs/op
```

This benchmark does not include HTTPS delivery.

### End-to-end burst

`LOGDETECTIVE_MEASURE=1 go test ./test/reliability -run TestMeasureBurstThroughput`

```text
generated=20000 unique=20000 write=30.049485ms delivered=1.390627046s write_eps=665569 delivered_eps=14382
```

Before the segment index, the same 20000-event burst delivered only about 10500 to 12500 events within 30 seconds because each batch rescanned the whole segment.

### Sustained generation

`LOGDETECTIVE_MEASURE=1 go test ./test/reliability -run TestSustainedTenThousandPerSecond`

```text
generated=30000 unique=30000 gen_duration=3.000485709s gen_eps=9998 until_delivered=3.805844321s delivered_eps=7883
```

The generator held about 10000 events/sec for 3 seconds. All 30000 unique events were delivered 0.8 seconds after generation stopped. `delivered_eps=7883` includes that drain tail; it is not a claim that delivery itself averaged only 7883 events/sec during the write window.

During that run, the reliability test process RSS rose from about 16 MiB to about 50 MiB and CPU reached about 95% of one core. Those samples include the test harness and fake backend, not a standalone agent process. File descriptor count and fsync latency were not recorded.

## Target

The 10000 events/sec target was met for this 3 second run on this host. It was not measured as a long soak. Correctness was checked by unique event count, not by elapsed time alone.
