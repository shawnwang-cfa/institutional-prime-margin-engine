"""Deterministic Marginal / Euler IM attribution matching the Go 9-point scenario grid."""

from __future__ import annotations

from pydantic import BaseModel, Field


SCENARIO_GRID = [
    ("CRASH_CRYPTO_-12PCT_FX_-3PCT", -0.12, -0.03),
    ("STRESS_CRYPTO_-12PCT_FX_+3PCT", -0.12, 0.03),
    ("DOWN_CRYPTO_-6PCT_FX_-1.5PCT", -0.06, -0.015),
    ("DOWN_CRYPTO_-6PCT_FX_+1.5PCT", -0.06, 0.015),
    ("FLAT_BASE", 0.0, 0.0),
    ("UP_CRYPTO_+6PCT_FX_-1.5PCT", 0.06, -0.015),
    ("UP_CRYPTO_+6PCT_FX_+1.5PCT", 0.06, 0.015),
    ("RALLY_CRYPTO_+12PCT_FX_-3PCT", 0.12, -0.03),
    ("RALLY_CRYPTO_+12PCT_FX_+3PCT", 0.12, 0.03),
]

BASE_HAIRCUT_BPS = {
    "RLUSD": 100.0,
    "USDC": 100.0,
    "USTB": 150.0,
    "EUR": 250.0,
    "CAD": 250.0,
    "BTC": 1500.0,
    "ETH": 2000.0,
}


class PositionInput(BaseModel):
    instrument_id: str
    instrument_type: str = Field(..., pattern="^(SPOT|PERP|FX_FORWARD)$")
    base_asset: str
    notional_usd: float = Field(..., description="Signed notional (+ long, - short)")
    basis_add_on_bps: float = Field(default=100.0, ge=0.0)


class CollateralInput(BaseModel):
    asset: str
    gross_value_usd: float = Field(..., ge=0.0)
    peg_deviation_bps: float = Field(default=0.0, ge=0.0)


class AccountInput(BaseModel):
    account_id: str
    positions: list[PositionInput]
    collaterals: list[CollateralInput]


def _scenario_loss(positions: list[PositionInput]) -> tuple[float, str, dict[str, float]]:
    worst_loss = 0.0
    worst_name = "FLAT_BASE"
    worst_leg_pnls: dict[str, float] = {}
    for name, c_shock, fx_shock in SCENARIO_GRID:
        total_pnl = 0.0
        leg_pnls: dict[str, float] = {}
        for p in positions:
            shock = fx_shock if p.instrument_type == "FX_FORWARD" else c_shock
            pnl = p.notional_usd * shock
            leg_pnls[p.instrument_id] = pnl
            total_pnl += pnl
        loss = -total_pnl if total_pnl < 0 else 0.0
        if loss > worst_loss:
            worst_loss = loss
            worst_name = name
            worst_leg_pnls = leg_pnls
    return worst_loss, worst_name, worst_leg_pnls


def _basis_add_on(positions: list[PositionInput]) -> float:
    gross_by_asset: dict[str, float] = {}
    net_by_asset: dict[str, float] = {}
    rate_by_asset: dict[str, float] = {}
    for p in positions:
        gross_by_asset[p.base_asset] = gross_by_asset.get(p.base_asset, 0.0) + abs(p.notional_usd)
        net_by_asset[p.base_asset] = net_by_asset.get(p.base_asset, 0.0) + p.notional_usd
        rate_by_asset[p.base_asset] = max(rate_by_asset.get(p.base_asset, 0.0), p.basis_add_on_bps)
    add_on = 0.0
    for asset, gross in gross_by_asset.items():
        matched = gross - abs(net_by_asset[asset])
        if matched > 0:
            add_on += (matched / 2.0) * (rate_by_asset[asset] / 10_000.0)
    return add_on


def compute_euler_attribution(acct: AccountInput) -> dict[str, object]:
    """Compute exact Euler-style IM decomposition so sum(leg_contributions) == total_im."""
    scen_loss, worst_scenario, worst_leg_pnls = _scenario_loss(acct.positions)
    basis_usd = _basis_add_on(acct.positions)
    total_im = scen_loss + basis_usd

    leg_attribution = []
    for p in acct.positions:
        # Euler contribution at the binding worst scenario (loss = -leg_pnl).
        euler_scen = -worst_leg_pnls.get(p.instrument_id, 0.0)
        # Allocate basis risk proportionally to leg absolute notional share when matched.
        total_abs = sum(abs(x.notional_usd) for x in acct.positions) or 1.0
        euler_basis = basis_usd * (abs(p.notional_usd) / total_abs)
        total_contrib = round(euler_scen + euler_basis, 2)
        share_pct = round((total_contrib / total_im) * 100.0, 2) if total_im > 0 else 0.0
        leg_attribution.append(
            {
                "instrument_id": p.instrument_id,
                "notional_usd": round(p.notional_usd, 2),
                "scenario_im_usd": round(euler_scen, 2),
                "basis_add_on_share_usd": round(euler_basis, 2),
                "total_im_contribution_usd": total_contrib,
                "share_of_total_im_pct": share_pct,
            }
        )

    # Collateral valuation with WWR penalty matching Go policy.
    net_crypto_delta = sum(p.notional_usd for p in acct.positions if p.base_asset in {"BTC", "ETH"})
    gross_notional = sum(abs(p.notional_usd) for p in acct.positions) or 1.0
    total_gross_coll = 0.0
    total_eff_coll = 0.0
    coll_breakdown = []
    for c in acct.collaterals:
        base_bps = BASE_HAIRCUT_BPS.get(c.asset, 3000.0)
        depeg_bps = max(0.0, c.peg_deviation_bps - 15.0) * 5.0 if c.asset in {"RLUSD", "USDC"} else 0.0
        wwr_bps = 0.0
        if c.asset in {"BTC", "ETH"} and net_crypto_delta > 0:
            ratio = min(1.0, (net_crypto_delta / gross_notional) * 2.0)
            wwr_bps = 1000.0 * ratio
        total_hc_bps = min(10_000.0, base_bps + depeg_bps + wwr_bps)
        eff = c.gross_value_usd * (1.0 - total_hc_bps / 10_000.0)
        total_gross_coll += c.gross_value_usd
        total_eff_coll += eff
        coll_breakdown.append(
            {
                "asset": c.asset,
                "gross_value_usd": round(c.gross_value_usd, 2),
                "total_haircut_bps": round(total_hc_bps, 2),
                "wwr_bps": round(wwr_bps, 2),
                "effective_value_usd": round(eff, 2),
            }
        )

    util_pct = round((total_im / total_eff_coll) * 100.0, 2) if total_eff_coll > 0 else 100.0
    return {
        "account_id": acct.account_id,
        "worst_scenario": worst_scenario,
        "scenario_loss_usd": round(scen_loss, 2),
        "basis_add_on_usd": round(basis_usd, 2),
        "total_im_usd": round(total_im, 2),
        "gross_collateral_usd": round(total_gross_coll, 2),
        "effective_collateral_usd": round(total_eff_coll, 2),
        "margin_utilization_pct": util_pct,
        "leg_attribution": leg_attribution,
        "collateral_breakdown": coll_breakdown,
    }
