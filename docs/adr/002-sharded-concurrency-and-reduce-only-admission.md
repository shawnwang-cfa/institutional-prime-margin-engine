# ADR-002: Sharded Concurrency & Reduce-Only Pre-Trade Admission

- **Status**: Accepted (`v0.2.0`)
- **Date**: 2026-12-27
- **Deciders**: Shawn Wang

## Context

In an institutional prime brokerage serving concurrent market makers across Spot, Perps, and FX Forwards, a single global `sync.RWMutex` around the account book creates severe head-of-line blocking under market volatility. Furthermore, a naive binary reject rule (`if utilization >= 100% { reject }`) traps breached accounts by preventing them from executing risk-reducing hedges or unwinds.

## Decision

1. **64-Shard Per-Account Lock Table (`internal/gatekeeper`)**:
   - Hash `account_id` via FNV-1a across 64 independent `accountShard` buckets, each owning its own `sync.RWMutex`.
   - Orders for different institutional accounts execute in full parallelism (**~486,000 checks/sec** on 4 vCPUs, **~2.06 µs/op**).
2. **Copy-on-Write What-If Evaluation**:
   - Before mutating shard state, clone the account's position slice, apply the incremental delta, and evaluate `before` vs `after` margin snapshots deterministically. Rejected orders leave shard state completely untouched.
3. **4-Tier Admission Policy with Reduce-Only Bypass**:
   - `< 75%` IM utilization: `ALLOW`
   - `75% – 100%` IM utilization: `ALLOW_WARN_75PCT` (flags pre-breach desks before buffers tighten)
   - `BREACH_IM` (`eff < IM`) or `LIQUIDATION_MM` (`eff < MM`): **Reject risk-increasing orders (`HARD_REJECT_NEW_RISK` / `REJECT_LIQUIDATION_LOCK`)**, while explicitly allowing orders that strictly decrease `CrossIM` or raise `ExcessEquityUSD` (`ALLOW_REDUCE_ONLY`).
   - Orders flagged `reduce_only: true` that would actually increase IM are rejected deterministically.

## Consequences

- **Positive**: High parallel throughput (~2.06 µs/op) with zero external dependencies, zero data races under `-race`, and safe risk unwinding during market stress.
- **Trade-off**: `cloneAccount` allocates `1,584 B/op` (`10 allocs/op`) per pre-trade check; acceptable for current microservice scale and straightforward to pool with `sync.Pool` if sub-microsecond latency is ever required.
