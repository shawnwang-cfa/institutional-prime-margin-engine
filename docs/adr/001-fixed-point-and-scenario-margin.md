# ADR-001: Fixed-Point Arithmetic & Scenario-Based Cross-Margining

- **Status**: Accepted (`v0.1.0`)
- **Date**: 2026-12-26
- **Deciders**: Shawn Wang

## Context

Institutional prime brokerages clearing multi-billion-dollar digital-asset and FX portfolios (including `RLUSD`/`USDC` stablecoin collateral) face two fundamental engineering risks in margin calculation:

1. **Floating-point rounding drift**: Using IEEE 754 `float64` for collateral equity, basis-point haircuts, and multi-venue netting causes non-deterministic penny/cent discrepancies across replay logs and audit reconciliations.
2. **Naive isolated margin vs. unguarded offset**: Charging isolated margin per leg penalizes market-neutral basis desks (`BTC Spot Long + BTC Perp Short`) with up to 10x excess capital drag, yet treating hedges as zero-risk ignores cross-venue basis blowouts and correlated collateral drawdowns (Wrong-Way Risk).

## Decision

1. **Overflow-Safe Fixed-Point (`internal/fixed`)**:
   - Represent all USD notionals as `int64` micro-dollars (`1_000_000 == $1.000000`) and all risk rates as integer basis points (`10_000 == 100.00%`).
   - Route all multiplication-and-division operations (`MulDiv`, `MulBps`, `NotionalUSD`) through 128-bit intermediate arithmetic via Go stdlib `math/bits.Mul64` / `bits.Div64` with explicit overflow errors.
2. **SPAN-Inspired 9-Point Cross-Asset Scenario Grid (`internal/margin`)**:
   - Evaluate the entire portfolio simultaneously across 9 correlated price shocks (`Crypto ±12% / ±6% / 0%` × `FX ±3% / ±1.5% / 0%`).
   - Add a conservative **Basis-Risk Add-On** (default `100 bps` on one-sided matched hedged notional) so market-neutral positions release **>90% capital efficiency** relative to isolated margin without ever collapsing required IM to zero.
3. **Dynamic Wrong-Way Risk (WWR) Haircut Policy**:
   - Apply tiered base haircuts (`RLUSD`/`USDC`: `1.0%`, `USTB`: `1.5%`, `EUR`/`CAD`: `2.5%`, `BTC`: `15%`, `ETH`: `20%`).
   - Add dynamic surcharges for: (a) stablecoin peg deviations above `15 bps` (`5x` slope), (b) single-stablecoin collateral concentration above `60%`, (c) ADV liquidity impact above `5%`, and (d) **Wrong-Way Risk (`+10%` max)** when a net-long crypto account posts correlated crypto collateral.

## Consequences

- **Positive**: 100% deterministic, zero-allocation core arithmetic suitable for sub-50µs pre-trade admission checks in Phase 2 (`v0.2.0`) and exact conservation-of-value netting proofs in Phase 3 (`v0.3.0`).
- **Trade-off**: Caller interfaces must scale prices/quantities by `1e6` micro-units, requiring explicit conversion helpers at REST/gRPC boundaries.
