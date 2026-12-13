#!/usr/bin/env bash
# Start the Prism mock (validates auth headers + request shapes) on 127.0.0.1:$MOCK_PORT.
# Usage: mock/run.sh server|client      Stop: docker rm -f finatic-sdk-mock-$MOCK_PORT
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; PORT="${MOCK_PORT:-4010}"; NAME="finatic-sdk-mock-$PORT"
python3 "$ROOT/mock/build_mock_spec.py" "${1:-server}"
docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" -p "127.0.0.1:$PORT:4010" -v "$ROOT/build:/spec:ro" \
  stoplight/prism:5 mock -m false -h 0.0.0.0 /spec/mock.json >/dev/null
for _ in $(seq 60); do
  curl -sf -o /dev/null "http://127.0.0.1:$PORT/api/v1/integrations" && { echo "mock ready on :$PORT"; exit 0; }
  sleep 1
done
docker logs "$NAME" | tail -20; exit 1
