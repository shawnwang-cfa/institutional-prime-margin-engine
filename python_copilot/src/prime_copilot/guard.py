"""Deterministic numeric grounding guard for AI-generated margin-call explanations."""

from __future__ import annotations

import re
from typing import Any

CLAIM_RE = re.compile(r"(?:\$\s*\d[\d,]*(?:\.\d+)?|\b\d+(?:\.\d+)?\s*%)")


def _collect_numbers(obj: Any, bucket: list[float]) -> None:
    if isinstance(obj, bool):
        return
    if isinstance(obj, (int, float)):
        bucket.append(float(obj))
    elif isinstance(obj, dict):
        for v in obj.values():
            _collect_numbers(v, bucket)
    elif isinstance(obj, list):
        for item in obj:
            _collect_numbers(item, bucket)


def verify_explanation_numbers(draft_text: str, computed_payload: dict[str, Any], tol: float = 0.01) -> tuple[bool, list[str]]:
    """Return (passed, offending_tokens). Every dollar/pct claim must match computed tool outputs."""
    allowed: list[float] = []
    _collect_numbers(computed_payload, allowed)
    offending: list[str] = []
    for match in CLAIM_RE.finditer(draft_text):
        raw = match.group(0).strip()
        cleaned = raw.replace("$", "").replace("%", "").replace(",", "").strip()
        try:
            val = float(cleaned)
        except ValueError:
            continue
        if not any(abs(val - ref) <= tol or (ref != 0 and abs(val - ref) / abs(ref) <= 0.005) for ref in allowed):
            offending.append(raw)
    return (len(offending) == 0), offending
