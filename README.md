# institutional-prime-margin-engine

[![CI](https://github.com/shawnwang-cfa/institutional-prime-margin-engine/actions/workflows/ci.yml/badge.svg)](https://github.com/shawnwang-cfa/institutional-prime-margin-engine/actions/workflows/ci.yml)
![Go 1.24](https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white)
![Python 3.12](https://img.shields.io/badge/Python-3.12-3776AB?logo=python&logoColor=white)
![Release](https://img.shields.io/badge/version-v1.0.0-success)

An **institutional digital-asset Prime Brokerage cross-margining, Wrong-Way Risk (WWR) haircut, sharded pre-trade gatekeeper, graph multilateral netting, liquidation waterfall, and AI risk-attribution copilot**—purpose-built for stablecoin-collateralized (`RLUSD`, `USDC`, `USTB`) multi-venue trading.

Engineered with a **Go 1.24 zero-dependency core** (~2.06 µs/op parallel pre-trade checks) paired with a **Python 3.12 FastAPI + MCP JSON-RPC 2.0 AI Copilot**.

---

## Architecture

```mermaid
flowchart TB
    Order["Pre-Trade Order Stream\n(Spot · Perps · FX Forwards)"] --> Gate["64-Shard Gatekeeper\n(Copy-on-Write · Reduce-Only Bypass)"]
    Gate --> Margin["Cross-Margin Scenario Engine\n(9-Point Grid + Basis Add-On)"]
    Coll["Collateral Pool\n(RLUSD · USDC · USTB · BTC/ETH)"] --> Haircut["Dynamic WWR Haircut Engine\n(Depeg + Conc + ADV + WWR)"]
    Margin --> Status["4-Tier Verdict\n(ALLOW · WARN_75PCT · ALLOW_REDUCE_ONLY · HARD_REJECT)"]
    Haircut --> Status
    Status --> Liq["Deterministic Liquidation Waterfall\n(4h SLA -> Instant Cure -> Slice Unwind)"]
    Netting["Graph Multilateral Netting\n(Cycle Canceling + CCP Star)"] -. Settles .-> Coll
    Status <-->|FastAPI + MCP JSON-RPC 2.0| Copilot["Python AI Attribution Copilot\n(Euler IM · Cure Optimizer · Guard)"]
```

## Measured Performance

See full report in [`BENCHMARKS.md`](BENCHMARKS.md) (`Go 1.24`, `Intel Xeon @ 2.30GHz`, `GOMAXPROCS=4`):

- **Cross-Margin Evaluation**: **`2.05 µs/op`** (`~488,000 evals/sec`, `584 B/op`)
- **Single-Account Pre-Trade Check**: **`4.52 µs/op`** (`~221,000 checks/sec`, `1,584 B/op`)
- **Parallel Sharded Pre-Trade Check (64 Shards)**: **`2.06 µs/op`** (`~486,000 checks/sec`, `1,584 B/op`)

## All 5 Milestones Complete (`v0.1.0` → `v1.0.0`)

- [x] **Phase 1 (`v0.1.0`) — Cross-Margin & Dynamic WWR Haircut Core**: Overflow-safe 128-bit `int64` fixed-point math (`internal/fixed`), 9-point cross-asset scenario grid with basis-risk add-on, dynamic `RLUSD`/`USDC` depeg & concentration haircuts, Wrong-Way Risk penalty, and [`ADR-001`](docs/adr/001-fixed-point-and-scenario-margin.md).
- [x] **Phase 2 (`v0.2.0`) — Sharded Pre-Trade Risk Gatekeeper & Benchmarks**: 64-shard FNV-1a lock table, Copy-on-Write what-if admission, `Reduce-Only` risk-reducing bypass, REST API (`internal/api`), Prometheus `/metrics`, [`BENCHMARKS.md`](BENCHMARKS.md), and [`ADR-002`](docs/adr/002-sharded-concurrency-and-reduce-only-admission.md).
- [x] **Phase 3 (`v0.3.0`) — Graph Multilateral Netting Compressor**: Bilateral folding, directed cycle elimination, CCP star netting with 1,000-graph property-based conservation proofs (`internal/netting`, `95.0%` coverage), and [`ADR-003`](docs/adr/003-graph-cycle-canceling-and-multilateral-netting.md).
- [x] **Phase 4 (`v0.4.0`) — Deterministic Liquidation Waterfall FSM**: Clock-injected Margin Call SLA grace periods, instant `RLUSD` cure, liquidity-aware deleveraging slicer (`internal/waterfall`), immutable audit trail, and [`ADR-004`](docs/adr/004-deterministic-liquidation-waterfall.md).
- [x] **Phase 5 (`v1.0.0`) — Python FastAPI + MCP AI Risk Attribution Copilot**: Exact Euler/Marginal IM decomposition, 3-strategy optimal cure solver (`INSTANT_RLUSD_TOP_UP`, `COLLATERAL_SWAP_TO_RLUSD`, `PARTIAL_RISK_UNWIND`), deterministic numeric anti-hallucination guard, and MCP JSON-RPC 2.0 server (`python_copilot/`).

## Quickstart

```bash
# Go core tests & benchmarks
go vet ./...
go test -race -cover -v ./...
make bench
go run ./cmd/server

# Python AI Attribution Copilot & MCP server
pip install -r python_copilot/requirements.txt pytest httpx
PYTHONPATH=python_copilot/src pytest -v python_copilot/tests
PYTHONPATH=python_copilot/src uvicorn prime_copilot.app:app --reload --port 8082
```

## REST & MCP Endpoints

| Service | Method | Path | Purpose |
| :--- | :--- | :--- | :--- |
| Go Core | `GET` | `/metrics` | Prometheus metrics (`prime_pretrade_*`) |
| Go Core | `POST` | `/v1/prime/accounts` | Register/update prime account |
| Go Core | `GET` | `/v1/prime/accounts/{id}/margin` | Live cross-margin & WWR haircut breakdown |
| Go Core | `POST` | `/v1/prime/pretrade-check` | Atomic pre-trade admission (`200` / `422`) |
| Go Core | `POST` | `/v1/prime/netting/compress` | 3-stage multilateral netting compression |
| Python Copilot | `POST` | `/v1/copilot/attribute` | Exact Euler IM decomposition |
| Python Copilot | `POST` | `/v1/copilot/cure-options` | 3-strategy cure optimizer (`RLUSD` top-up / swap / unwind) |
| Python Copilot | `POST` | `/v1/copilot/verify-narrative` | Deterministic numeric anti-hallucination verifier |
| Python Copilot | `POST` | `/mcp` | MCP JSON-RPC 2.0 tool server |

## License

MIT — © 2026 Shawn Wang
