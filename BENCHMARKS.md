# Pre-Trade Risk Gatekeeper Benchmarks (`v0.2.0`)

All numbers measured directly via `go test -run=^$ -bench=. -benchmem -benchtime=1s ./internal/gatekeeper`.

## Environment
- **Go**: `1.24.3 linux/amd64`
- **CPU**: `Intel(R) Xeon(R) CPU @ 2.30GHz` (`GOMAXPROCS=4`)
- **Account Fixture**: 3 cross-margined legs (`BTC-SPOT`, `BTC-PERP`, `EUR-USD-FWD`) + 2 collateral assets (`RLUSD`, `USTB`) evaluated across the full 9-point scenario grid and dynamic WWR haircut engine.

## Measured Results

| Benchmark | Iterations | Latency (`ns/op`) | Throughput (approx) | Memory (`B/op`) | Allocs (`allocs/op`) |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `BenchmarkMarginEvaluateBasisTrade-4` | 544,844 | **2,048 ns** (`2.05 µs`) | ~488,000 evals/sec | 584 B | 4 |
| `BenchmarkPreTradeCheckSingleAccount-4` | 238,486 | **4,519 ns** (`4.52 µs`) | ~221,000 checks/sec | 1,584 B | 10 |
| `BenchmarkPreTradeCheckParallelSharded-4` | 510,372 | **2,056 ns** (`2.06 µs`) | ~486,000 checks/sec | 1,584 B | 10 |

## Reproduce

```bash
make bench
# or:
go test -run=^$ -bench=. -benchmem -benchtime=1s ./internal/gatekeeper
```
