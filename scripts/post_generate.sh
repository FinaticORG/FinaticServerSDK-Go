#!/usr/bin/env bash
# Write the webhook event-type table, then gofmt every generated file so the
# tree is deterministic and vet-clean.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
python3 scripts/gen_webhook_event_types.py
# Numbers are Decimal (exact decimal text, COV15-04); a spec default is emitted as a bare float
# literal (`var x Decimal = 0.8`), which does not compile for a string type. Quote it.
python3 - <<'PY'
import pathlib, re
pat = re.compile(r"(\bDecimal = )(-?[0-9][0-9.eE+-]*)$", re.M)
for path in pathlib.Path(".").glob("model_*.go"):
    text = path.read_text()
    fixed = pat.sub(r'\1"\2"', text)
    if fixed != text:
        path.write_text(fixed)
PY
mapfile -t files < <(grep '\.go$' .openapi-generator/FILES; echo webhook_event_types.go)
if command -v gofmt >/dev/null 2>&1; then
  gofmt -w "${files[@]}"
else
  docker run --rm -u "$(id -u):$(id -g)" -v "$ROOT:/w" -w /w golang:1.23 gofmt -w "${files[@]}"
fi
