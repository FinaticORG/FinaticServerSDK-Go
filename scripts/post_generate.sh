#!/usr/bin/env bash
# Write the webhook event-type table, then gofmt every generated file so the
# tree is deterministic and vet-clean.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
python3 scripts/gen_webhook_event_types.py
mapfile -t files < <(grep '\.go$' .openapi-generator/FILES; echo webhook_event_types.go)
if command -v gofmt >/dev/null 2>&1; then
  gofmt -w "${files[@]}"
else
  docker run --rm -u "$(id -u):$(id -g)" -v "$ROOT:/w" -w /w golang:1.23 gofmt -w "${files[@]}"
fi
