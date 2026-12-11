# Comm benchmarks

Micro-benchmarks of the P2P communication layer (`internal/view/comm`).
`BenchmarkComm` runs the benchmarks of `commtest.Bench`
(`platform/view/services/comm/commtest`) once per transport, `websocket` and
`libp2p`, between nodes on loopback, so the two transports can be compared
under identical workloads.

The nodes are real `comm.P2PNode`s over real hosts: WebSocket uses mutual TLS
with certificates issued by a throwaway CA and a static ID router, and libp2p
nodes dial each other by address. Keys are generated per benchmark; no fixtures
or Fabric binaries are needed.

## Benchmarks

| Benchmark                                                 | Measures                                                                                                                                                                     |
| --------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `BenchmarkComm/transport=<t>/RoundTrip/size=<n>`          | Steady-state latency of one request/echo exchange on a single long-lived session, for 64 B, 1 KiB, 64 KiB and 1 MiB payloads. Session setup and the first dial are excluded. |
| `BenchmarkComm/transport=<t>/SessionSetup`                | One full session lifecycle per op: open, one 64 B exchange, close on both sides. The transport connection is already up.                                                     |
| `BenchmarkComm/transport=<t>/ParallelRoundTrip`           | Throughput of `GOMAXPROCS` concurrent senders, each on its own session, sharing the node pair. 1 KiB payloads. The sessions are opened before timing starts.                 |
| `BenchmarkComm/transport=<t>/Mesh/nodes=<n>/sessions=<s>` | A full mesh of 3 or 5 nodes with 1 or 4 long-lived sessions per ordered pair, all exchanging 1 KiB round trips at once.                                                      |

Units:

- `ns/op` is the mean time per op. In the parallel and mesh benchmarks ops
  overlap, so it is wall time divided by ops, the inverse of throughput.
- `p50-ns` and `p99-ns` are the median and 99th percentile of a single op,
  measured by the sender: one round trip, or in `SessionSetup` one full
  session lifecycle.
- `TPS` is ops per second. `MB/s` counts payload bytes in both directions.
- `B/op` and `allocs/op` cover both ends of the exchange, since all nodes run in
  the benchmark process.

## Running

```bash
go install golang.org/x/perf/cmd/benchstat@latest   # benchstat is not part of make install-tools
cd integration
go test -run '^$' -bench . -benchtime 2s -count 10 ./benchmark/comm/ | tee comm.txt
benchstat -col /transport comm.txt   # websocket vs libp2p side by side
```

Logs are off by default so that they do not interleave with results; set
`FSC_LOGSPEC` (e.g. `error` or `fsc.platform.view.comm=debug:error`) to
see them.
