#!/usr/bin/env bash
# CI gate: the curated spec and the generated tree must match what is committed.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
PROFILE=$(sed -n 's#^inputSpec: /work/spec/curated/\([a-z]*\)\..*#\1#p' config/openapi-generator.yaml)
python3 scripts/curate_spec.py --check --profile "$PROFILE"
scripts/generate.sh
if [ -n "$(git status --porcelain --untracked-files=all -- . ':(exclude)build')" ]; then
  echo "Generated code drifts from the committed tree. Run scripts/generate.sh and commit:" >&2
  git status --short --untracked-files=all -- . ':(exclude)build' | head -50 >&2
  git diff --stat | tail -5 >&2
  exit 1
fi
echo "generated SDK is reproducible from spec/finaticapi-v1.json"
