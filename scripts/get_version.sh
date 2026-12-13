#!/usr/bin/env bash
# Print the SDK version (source of truth: version.go).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
sed -n 's/^const Version = "\(.*\)"$/\1/p' "$ROOT/version.go"
