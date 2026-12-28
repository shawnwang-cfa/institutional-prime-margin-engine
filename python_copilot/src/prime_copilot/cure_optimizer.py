"""Optimal cure solver comparing RLUSD top-up, collateral swap, and partial hedge/unwind."""

from __future__ import annotations

from .attribution import AccountInput, compute_euler_attribution


def compute_cure_options(acct: AccountInput, target_utilization_pct: float = 70.0) -> dict[str, object]:
    attr = compute_euler_attribution(acct)
    total_im = float(attr["total_im_usd"])
    eff_coll = float(attr["effective_collateral_usd"])
    cur_util = float(attr["margin_utilization_pct"])

    if total_im <= 0 or cur_util <= target_utilization_pct:
        return {
            "account_id": acct.account_id,
            "current_utilization_pct": cur_util,
            "target_utilization_pct": target_utilization_pct,
            "action_required": False,
            "options": [],
        }

    target_ratio = target_utilization_pct / 100.0
    required_eff_coll = total_im / target_ratio
    eff_shortfall = max(0.0, required_eff_coll - eff_coll)

    # Option 1: Instant RLUSD cash top-up (1.00% haircut -> divide shortfall by 0.99).
    rlusd_topup_usd = round(eff_shortfall / 0.99, 2)

    # Option 2: Swap highest-haircut volatile collateral into RLUSD.
    swap_option = None
    volatile = [c for c in attr["collateral_breakdown"] if c["asset"] in {"BTC", "ETH"}]
    if volatile:
        top_vol = max(volatile, key=lambda x: x["total_haircut_bps"])
        gain_per_usd = (top_vol["total_haircut_bps"] - 100.0) / 10_000.0
        if gain_per_usd > 0:
            swap_needed = min(float(top_vol["gross_value_usd"]), eff_shortfall / gain_per_usd)
            swap_option = {
                "strategy": "COLLATERAL_SWAP_TO_RLUSD",
                "from_asset": top_vol["asset"],
                "swap_notional_usd": round(swap_needed, 2),
                "effective_equity_unlocked_usd": round(swap_needed * gain_per_usd, 2),
            }

    # Option 3: Unwind fraction of highest-IM-contributing leg.
    target_im = eff_coll * target_ratio
    im_to_cut = max(0.0, total_im - target_im)
    top_leg = max(attr["leg_attribution"], key=lambda x: x["total_im_contribution_usd"])
    leg_im = max(float(top_leg["total_im_contribution_usd"]), 1e-6)
    unwind_frac = min(1.0, im_to_cut / leg_im)
    unwind_notional = round(abs(float(top_leg["notional_usd"])) * unwind_frac, 2)

    options = [
        {
            "strategy": "INSTANT_RLUSD_TOP_UP",
            "rlusd_amount_usd": rlusd_topup_usd,
            "resulting_utilization_pct": target_utilization_pct,
        },
        {
            "strategy": "PARTIAL_RISK_UNWIND",
            "instrument_id": top_leg["instrument_id"],
            "reduce_notional_usd": unwind_notional,
            "im_reduction_target_usd": round(im_to_cut, 2),
            "resulting_utilization_pct": target_utilization_pct,
        },
    ]
    if swap_option is not None:
        options.insert(1, swap_option)

    return {
        "account_id": acct.account_id,
        "current_utilization_pct": cur_util,
        "target_utilization_pct": target_utilization_pct,
        "action_required": True,
        "effective_equity_shortfall_usd": round(eff_shortfall, 2),
        "options": options,
    }
