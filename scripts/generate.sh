#!/usr/bin/env bash
# Curate the pinned FinaticAPI artifact and regenerate this SDK's core.
# Usage: scripts/generate.sh
# Needs python3 and docker. Hand-written files (anything not listed in
# <outputDir>/.openapi-generator/FILES) are never touched.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
GEN_IMAGE="openapitools/openapi-generator-cli:v7.18.0"
CONFIG=config/openapi-generator.yaml
PROFILE=$(sed -n 's#^inputSpec: /work/spec/curated/\([a-z]*\)\..*#\1#p' "$CONFIG")
scripts/tooling.sh curate_spec --profile "$PROFILE" >/dev/null
out=$(sed -n 's#^outputDir: /work/\{0,1\}##p' "$CONFIG"); out=${out:-.}
# Remove previously generated files so schemas dropped from the spec do not linger.
if [ -f "$out/.openapi-generator/FILES" ]; then
  (cd "$out" && xargs -r -d '\n' rm -f -- < .openapi-generator/FILES)
fi
mkdir -p build
docker run --rm -u "$(id -u):$(id -g)" -v "$ROOT:/work" "$GEN_IMAGE" generate \
  -c "/work/$CONFIG" \
  --inline-schema-name-mappings Notional=Notional2,Timeinforce=Timeinforce1 \
  --global-property apiDocs=false,modelDocs=false,apiTests=false,modelTests=false \
  --skip-validate-spec >build/generate.log 2>&1 \
  || { echo "generate FAILED (build/generate.log)" >&2; tail -30 build/generate.log >&2; exit 1; }
if [ -x scripts/post_generate.sh ]; then scripts/post_generate.sh; fi
echo "generated $PROFILE SDK -> $out ($(grep -c WARN build/generate.log || true) generator warnings)"
