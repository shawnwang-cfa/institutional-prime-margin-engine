# institutional-prime-margin-engine

[![CI](https://github.com/shawnwang-cfa/institutional-prime-margin-engine/actions/workflows/ci.yml/badge.svg)](https://github.com/shawnwang-cfa/institutional-prime-margin-engine/actions/workflows/ci.yml)
![Go 1.24](https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white)
![Release](https://img.shields.io/badge/version-v0.4.0-blue)

An **institutional digital-asset Prime Brokerage cross-margining, Wrong-Way Risk (WWR) haircut, sharded pre-trade gatekeeper, graph multilateral netting, and liquidation engine**—designed for stablecoin-collateralized (`RLUSD`, `USDC`, `USTB`) multi-venue trading.

Built with **Go 1.24 (zero external dependencies)** for deterministic, microsecond-scale core risk evaluation, evolving across 5 versioned milestones (`v0.1.0` → `v1.0.0`).

---

## Architecture

```mermaid
flowchart LR
    Order["Pre-Trade Order Stream\n(Spot · Perps · FX Forwards)"] --> Gate["64-Shard Gatekeeper\n(Copy-on-Write · Reduce-Only Bypass)"]
    Gate --> Margin["Cross-Margin Scenario Engine\n(9-Point Grid + Basis Add-On)"]
    Coll["Collateral Pool\n(RLUSD · USDC · USTB · BTC/ETH)"] --> Haircut["Dynamic WWR Haircut Engine\n(Depeg + Conc + ADV + WWR)"]
    Margin --> Status["4-Tier Verdict\n(ALLOW · WARN_75PCT · ALLOW_REDUCE_ONLY · HARD_REJECT)"]
    Haircut --> Status
    Status --> Liq["Deterministic Liquidation Waterfall\n(4h SLA -> Instant Cure -> Slice Unwind)"]
    Netting["Graph Multilateral Netting\n(Cycle Canceling + CCP Star)"] -. Settles .-> Coll
```

## Measured Performance (`v0.2.0`)

See full report in [`BENCHMARKS.md`](BENCHMARKS.md) (`Intel Xeon @ 2.30GHz`, `GOMAXPROCS=4`):

- **Cross-Margin Evaluation**: **`2.05 µs/op`** (`~488,000 evals/sec`, `584 B/op`)
- **Single-Account Pre-Trade Check**: **`4.52 µs/op`** (`~221,000 checks/sec`, `1,584 B/op`)
- **Parallel Sharded Pre-Trade Check (64 Shards)**: **`2.06 µs/op`** (`~486,000 checks/sec`, `1,584 B/op`)

## Phased Engineering Roadmap

- [x] **Phase 1 (`v0.1.0`) — Cross-Margin & Dynamic WWR Haircut Core**: Overflow-safe 128-bit `int64` fixed-point math (`internal/fixed`), 9-point cross-asset scenario grid with basis-risk add-on, dynamic `RLUSD`/`USDC` depeg & concentration haircuts, Wrong-Way Risk penalty, and [`ADR-001`](docs/adr/001-fixed-point-and-scenario-margin.md).
- [x] **Phase 2 (`v0.2.0`) — Sharded Pre-Trade Risk Gatekeeper & Benchmarks**: 64-shard FNV-1a lock table, Copy-on-Write what-if admission, `Reduce-Only` risk-reducing bypass, REST API (`internal/api`), Prometheus `/metrics`, [`BENCHMARKS.md`](BENCHMARKS.md), and [`ADR-002`](docs/adr/002-sharded-concurrency-and-reduce-only-admission.md).
- [x] **Phase 3 (`v0.3.0`) — Graph Multilateral Netting Compressor**: Bilateral folding, directed cycle elimination, CCP star netting with 1,000-graph property-based conservation proofs (`internal/netting`), and [`ADR-003`](docs/adr/003-graph-cycle-canceling-and-multilateral-netting.md).
- [x] **Phase 4 (`v0.4.0`) — Deterministic Liquidation Waterfall FSM**: Clock-injected Margin Call SLA grace periods, instant `RLUSD` cure, liquidity-aware deleveraging slicer (`internal/waterfall`), immutable audit trail, and [`ADR-004`](docs/adr/004-deterministic-liquidation-waterfall.md).
- [ ] **Phase 5 (`v1.0.0`) — Python FastAPI + MCP AI Risk Attribution Copilot**: Marginal/Euler IM attribution, optimal `RLUSD` top-up / hedge cure solver, and guardrailed narrative explainer.

## REST API (`v0.2.0`)

| Method | Path | Purpose |
| :--- | :--- | :--- |
| `GET` | `/healthz` | Service health check |
| `GET` | `/metrics` | Prometheus metrics (`prime_pretrade_allowed_total`, `prime_pretrade_rejected_total`, etc.) |
| `POST` | `/v1/prime/accounts` | Register/update an institutional prime account |
| `GET` | `/v1/prime/accounts/{id}/margin` | Live cross-margin snapshot & collateral haircut breakdown |
| `POST` | `/v1/prime/pretrade-check` | Atomic pre-trade admission check (`200` allow / `422` reject) |

## Quickstart

```bash
go vet ./...
go test -race -cover -v ./...
make bench
go run ./cmd/server
```

## License

MIT — © 2026 Shawn Wang
