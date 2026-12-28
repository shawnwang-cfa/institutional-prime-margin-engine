"""FastAPI + MCP JSON-RPC 2.0 AI Risk Attribution Copilot."""

from __future__ import annotations

import json
from typing import Any

from fastapi import FastAPI
from pydantic import BaseModel, Field

from .attribution import AccountInput, compute_euler_attribution
from .cure_optimizer import compute_cure_options
from .guard import verify_explanation_numbers


class CureRequest(BaseModel):
    account: AccountInput
    target_utilization_pct: float = Field(default=70.0, gt=0.0, lt=100.0)


class VerifyNarrativeRequest(BaseModel):
    draft_text: str
    computed_payload: dict[str, Any]


class MCPRequest(BaseModel):
    jsonrpc: str = "2.0"
    id: int | str | None = 1
    method: str
    params: dict[str, Any] = Field(default_factory=dict)


app = FastAPI(
    title="Prime Margin AI Risk Attribution Copilot",
    version="1.0.0",
    description="Euler IM attribution, optimal RLUSD cure solver, numeric anti-hallucination guard, and MCP JSON-RPC 2.0 server.",
)


@app.get("/healthz")
def healthz() -> dict[str, str]:
    return {"status": "ok", "service": "prime-margin-ai-copilot", "version": "1.0.0"}


@app.post("/v1/copilot/attribute")
def attribute(acct: AccountInput) -> dict[str, Any]:
    return compute_euler_attribution(acct)


@app.post("/v1/copilot/cure-options")
def cure_options(req: CureRequest) -> dict[str, Any]:
    return compute_cure_options(req.account, target_utilization_pct=req.target_utilization_pct)


@app.post("/v1/copilot/verify-narrative")
def verify_narrative(req: VerifyNarrativeRequest) -> dict[str, Any]:
    passed, offending = verify_explanation_numbers(req.draft_text, req.computed_payload)
    return {"passed": passed, "offending_tokens": offending}


@app.post("/mcp")
def mcp_endpoint(req: MCPRequest) -> dict[str, Any]:
    if req.method == "initialize":
        return {
            "jsonrpc": "2.0",
            "id": req.id,
            "result": {
                "protocolVersion": "2024-11-05",
                "serverInfo": {"name": "prime-margin-ai-copilot", "version": "1.0.0"},
                "capabilities": {"tools": {}},
            },
        }
    if req.method == "tools/list":
        return {
            "jsonrpc": "2.0",
            "id": req.id,
            "result": {
                "tools": [
                    {
                        "name": "attribute_margin_im",
                        "description": "Compute exact Euler / marginal IM attribution across every position leg and WWR collateral haircut.",
                        "inputSchema": AccountInput.model_json_schema(),
                    },
                    {
                        "name": "solve_optimal_cure",
                        "description": "Compare RLUSD cash top-up, volatile-collateral swap, and partial unwind options to hit target utilization.",
                        "inputSchema": CureRequest.model_json_schema(),
                    },
                ]
            },
        }
    if req.method == "tools/call":
        name = req.params.get("name")
        args = req.params.get("arguments", {})
        if name == "attribute_margin_im":
            out = compute_euler_attribution(AccountInput.model_validate(args))
        elif name == "solve_optimal_cure":
            parsed = CureRequest.model_validate(args)
            out = compute_cure_options(parsed.account, target_utilization_pct=parsed.target_utilization_pct)
        else:
            return {"jsonrpc": "2.0", "id": req.id, "error": {"code": -32602, "message": f"Unknown tool: {name}"}}
        return {
            "jsonrpc": "2.0",
            "id": req.id,
            "result": {"content": [{"type": "text", "text": json.dumps(out)}], "structuredContent": out},
        }
    return {"jsonrpc": "2.0", "id": req.id, "error": {"code": -32601, "message": f"Method not found: {req.method}"}}
