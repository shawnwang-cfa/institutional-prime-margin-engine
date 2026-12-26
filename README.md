# institutional-prime-margin-engine

[![CI](https://github.com/shawnwang-cfa/institutional-prime-margin-engine/actions/workflows/ci.yml/badge.svg)](https://github.com/shawnwang-cfa/institutional-prime-margin-engine/actions/workflows/ci.yml)
![Go 1.24](https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white)
![Release](https://img.shields.io/badge/version-v0.1.0-blue)

An **institutional digital-asset Prime Brokerage cross-margining, Wrong-Way Risk (WWR) haircut, graph multilateral netting, and liquidation engine**—designed for stablecoin-collateralized (`RLUSD`, `USDC`, `USTB`) multi-venue trading.

Built with **Go 1.24 (zero external dependencies)** for deterministic, sub-50µs core risk evaluation, evolving across 5 versioned milestones (`v0.1.0` → `v1.0.0`).

---

## Architecture

```mermaid
flowchart LR
    Pos["Multi-Asset Positions\n(Spot · Perps · FX Forwards)"] --> Margin["Cross-Margin Scenario Engine\n(9-Point Grid + Basis Add-On)"]
    Coll["Collateral Pool\n(RLUSD · USDC · USTB · BTC/ETH)"] --> Haircut["Dynamic WWR Haircut Engine\n(Depeg + Conc + ADV + WWR)"]
    Margin --> Status["4-Tier Margin Status\n(OK · WARN_75PCT · BREACH_IM · LIQUIDATION_MM)"]
    Haircut --> Status
```

## Phased Engineering Roadmap

- [x] **Phase 1 (`v0.1.0`) — Cross-Margin & Dynamic WWR Haircut Core**: Overflow-safe 128-bit `int64` fixed-point math (`internal/fixed`), 9-point cross-asset scenario grid with basis-risk add-on, dynamic `RLUSD`/`USDC` depeg & concentration haircuts, Wrong-Way Risk penalty, and [`ADR-001`](docs/adr/001-fixed-point-and-scenario-margin.md).
- [ ] **Phase 2 (`v0.2.0`) — Sharded Pre-Trade Risk Gatekeeper & Benchmarks**: Per-account sharded locks, `Reduce-Only` admission gating, REST API, `go test -bench` latency report (`BENCHMARKS.md`), and `ADR-002`.
- [ ] **Phase 3 (`v0.3.0`) — Graph Multilateral Netting Compressor**: Bilateral folding, directed cycle elimination, CCP star netting with conservation-of-value fuzz proofs, and `ADR-003`.
- [ ] **Phase 4 (`v0.4.0`) — Deterministic Liquidation Waterfall FSM**: Clock-injected Margin Call SLA grace periods, liquidity-aware deleveraging slicer, and `ADR-004`.
- [ ] **Phase 5 (`v1.0.0`) — Python FastAPI + MCP AI Risk Attribution Copilot**: Marginal/Euler IM attribution, optimal `RLUSD` top-up / hedge cure solver, and guardrailed narrative explainer.

## Phase 1 Verification Highlights (`v0.1.0`)

- **Basis Trade Capital Efficiency**: `$10M` BTC Spot Long + `$10M` BTC Perp Short drops required IM from `$2.40M` (isolated) to `$100K` (cross + conservative 1% basis add-on) — **>95% capital freed**.
- **Wrong-Way Risk (WWR)**: Directional long crypto account posting BTC collateral automatically receives a `+10.00%` WWR haircut surcharge (`15% → 25% total`).
- **Stablecoin Depeg & Concentration**: `RLUSD` at `30 bps` peg deviation triggers a dynamic `+75 bps` depeg surcharge; exceeding `60%` single-stablecoin collateral share adds tiered concentration haircuts.

## Quickstart

```bash
go vet ./...
go test -race -cover -v ./...
```

## License

MIT — © 2026 Shawn Wang
