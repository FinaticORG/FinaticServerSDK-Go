#!/usr/bin/env python3
"""Build build/mock.json for Prism from this SDK's curated spec.

The FinaticAPI artifact carries `"example": {}` on several response models
(TokenResponseData, SessionResponseData, ...) which violates their own
`required` lists; Prism static mode would serve those empty objects. Drop the
empty examples and pin fixed examples for the smoke path so every language
asserts the same values.
Usage: mock/build_mock_spec.py server|client
"""
import json
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
profile = sys.argv[1] if len(sys.argv) > 1 else "server"
spec = json.loads((ROOT / f"spec/curated/{profile}.json").read_text())


def strip_empty_examples(node):
    if isinstance(node, dict):
        if node.get("example") == {}:
            del node["example"]
        for v in node.values():
            strip_empty_examples(v)
    elif isinstance(node, list):
        for v in node:
            strip_empty_examples(v)


strip_empty_examples(spec)

EXAMPLES = {
    ("/api/v1/session/init", "post"): {"one_time_token": "ott_mock_123", "expires_at": "2026-12-12T12:00:00Z"},
    ("/api/v1/session/start", "post"): {"session_id": "sess_mock_123", "company_id": "co_mock", "user_id": "user_mock", "status": "active", "expires_at": "2026-12-12T13:00:00Z"},
    ("/api/v1/session/portal", "get"): {"portal_url": "https://connect.finatic.dev/portal/tok_mock"},
    ("/api/v1/accounts", "get"): [
        {"accountId": "acc_mock_1", "brokerId": "alpaca", "accountName": "Mock Brokerage", "accountType": "margin", "currency": "USD", "syncStatus": "ready"},
        {"accountId": "acc_mock_2", "brokerId": "tastytrade", "accountName": "Mock IRA", "accountType": "ira", "currency": "USD", "syncStatus": "ready"},
    ],
}
for (path, method), data in EXAMPLES.items():
    if path not in spec["paths"]:
        continue
    op = spec["paths"][path][method]
    resp = op["responses"]["200"]["content"]["application/json"]
    resp["example"] = {"success": {"data": data, "meta": None}, "error": None, "warning": None, "trace_id": "trace_mock"}

(ROOT / "build").mkdir(exist_ok=True)
(ROOT / "build/mock.json").write_text(json.dumps(spec, indent=2, sort_keys=True) + "\n")
print(f"wrote build/mock.json ({profile})")
