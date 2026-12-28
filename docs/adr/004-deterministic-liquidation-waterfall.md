# ADR-004: Clock-Injected Deterministic Liquidation Waterfall FSM

- **Status**: Accepted (`v0.4.0`)
- **Date**: 2026-12-28
- **Deciders**: Shawn Wang

## Context

Retail crypto exchanges execute abrupt full-account liquidations the instant equity dips below maintenance margin. Institutional prime brokerages instead operate SLA-driven **Margin Call grace periods**, prioritize **instant `RLUSD`/`USDC` collateral cures**, and unwind breached accounts via **liquidity-aware partial slicing** to minimize market impact.

## Decision

1. **Injected `Clock` Interface (`internal/waterfall`)**:
   - Decouple state transitions from `time.Now()` so multi-hour SLA grace expiries (e.g., 4 hours) execute deterministically in `<1 ms` during CI tests via `FakeClock`.
2. **State Machine Lifecycle**:
   - `HEALTHY` → `WARN_75PCT` → `MARGIN_CALL_GRACE` (4h SLA for `BREACH_IM`) → `DELEVERAGING` (immediate if `LIQUIDATION_MM`) → `CURED` or `DEFAULT_FUND_ABSORPTION`.
3. **Liquidity-Aware Slicing**:
   - Rank legs by **IM released per basis point of estimated slippage** (derived from venue/ADV depth) and slice `25%` per step rather than liquidating 100% of an account.
4. **Immutable Audit Trail**:
   - Emit structured `AuditEvent` entries capturing timestamp, state delta, action, and before/after IM and collateral values for regulatory and counterparty dispute review.

## Consequences

- **Positive**: Fully deterministic, replayable liquidation behavior with zero flaky timer tests and minimal forced slippage.
- **Trade-off**: Slippage estimates currently use tiered ADV parameters; production deployment would plug in live L2 orderbook depth snapshots.
