import math

from fastapi.testclient import TestClient

from prime_copilot.app import app

client = TestClient(app)


def _sample_account() -> dict:
    return {
        "account_id": "fund_alpha",
        "positions": [
            {"instrument_id": "BTC-PERP", "instrument_type": "PERP", "base_asset": "BTC", "notional_usd": 1_000_000.0},
            {"instrument_id": "EUR-USD-FWD", "instrument_type": "FX_FORWARD", "base_asset": "EUR", "notional_usd": 500_000.0},
        ],
        "collaterals": [
            {"asset": "BTC", "gross_value_usd": 100_000.0},
            {"asset": "RLUSD", "gross_value_usd": 70_000.0},
        ],
    }


def test_euler_im_sums_to_total_and_wwr_applies() -> None:
    r = client.post("/v1/copilot/attribute", json=_sample_account())
    assert r.status_code == 200
    body = r.json()
    leg_sum = sum(l["total_im_contribution_usd"] for l in body["leg_attribution"])
    assert math.isclose(leg_sum, body["total_im_usd"], abs_tol=0.05)
    btc_coll = next(c for c in body["collateral_breakdown"] if c["asset"] == "BTC")
    assert btc_coll["wwr_bps"] > 0


def test_cure_optimizer_returns_all_three_strategies() -> None:
    r = client.post("/v1/copilot/cure-options", json={"account": _sample_account(), "target_utilization_pct": 70.0})
    assert r.status_code == 200
    body = r.json()
    assert body["action_required"] is True
    strategies = {opt["strategy"] for opt in body["options"]}
    assert strategies == {"INSTANT_RLUSD_TOP_UP", "COLLATERAL_SWAP_TO_RLUSD", "PARTIAL_RISK_UNWIND"}


def test_guard_blocks_hallucinated_figures() -> None:
    payload = client.post("/v1/copilot/attribute", json=_sample_account()).json()
    bad = client.post(
        "/v1/copilot/verify-narrative",
        json={"draft_text": "Account IM is $777,777.00 with 42.5% utilization.", "computed_payload": payload},
    ).json()
    assert bad["passed"] is False
    assert len(bad["offending_tokens"]) == 2


def test_mcp_lifecycle() -> None:
    listed = client.post("/mcp", json={"jsonrpc": "2.0", "id": 1, "method": "tools/list"}).json()
    names = {t["name"] for t in listed["result"]["tools"]}
    assert names == {"attribute_margin_im", "solve_optimal_cure"}

    called = client.post(
        "/mcp",
        json={"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {"name": "attribute_margin_im", "arguments": _sample_account()}},
    ).json()
    assert called["result"]["structuredContent"]["total_im_usd"] > 0
