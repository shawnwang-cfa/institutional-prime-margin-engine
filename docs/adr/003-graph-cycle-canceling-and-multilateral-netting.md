# ADR-003: Graph Cycle Canceling & Multilateral CCP Netting

- **Status**: Accepted (`v0.3.0`)
- **Date**: 2026-12-28
- **Deciders**: Shawn Wang

## Context

Institutional settlement flows across CEXs, OTC desks, custodians, and market makers generate circular obligations (e.g., `MM_A → CEX_1 → MM_B → MM_A`). Gross settlement ties up massive intraday `RLUSD`/`USDC` liquidity and incurs redundant on-chain transaction fees and operational settlement risk.

## Decision

Implement a deterministic 3-stage netting compressor in `internal/netting`:

1. **Bilateral Pairwise Folding**: Collapse opposing obligations (`A→B` and `B→A`) into a single net edge.
2. **Directed Debt-Cycle Elimination**: Repeatedly locate directed cycles via lexicographically ordered DFS and cancel the bottleneck edge around each cycle using **zero external liquidity**.
3. **Multilateral CCP Star Netting**: Map each participant's net obligation against a single clearing node (`CCP_CLEARING`), reducing `|E|` transfers to at most `|V|` transfers.
4. **Runtime Conservation-of-Value Proof**: Assert mathematically before returning that every participant's net position is identical across gross, bilateral, post-cycle, and CCP stages, and sums identically to zero (`∑ net(v) == 0`).

## Consequences

- **Positive**: Verified across 1,000 randomized directed graphs in CI (`TestPropertyBasedRandomGraphsConservation`); achieves **60%–100%** gross settlement volume compression in typical institutional topologies.
- **Trade-off**: CCP star netting assumes participants trust a central clearing house/escrow; when operating peer-to-peer without a CCP, callers can execute `PostCycleEdges` directly.
