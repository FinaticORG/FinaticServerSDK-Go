#!/usr/bin/env bash
# The generated client lives in the openapi/ sub-package (config/openapi-generator.yaml outputDir).
# Write the webhook event-type table and the root alias file (the root package re-exports the whole
# openapi surface so `finatic.Account`, `finatic.APIClient`, ... keep working), then gofmt everything
# generated so the tree is deterministic and vet-clean.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
python3 scripts/gen_webhook_event_types.py
# Numbers are Decimal (exact decimal text, COV15-04); a spec default is emitted as a bare float
# literal (`var x Decimal = 0.8`), which does not compile for a string type. Quote it.
python3 - <<'PY'
import pathlib, re
pat = re.compile(r"(\bDecimal = )(-?[0-9][0-9.eE+-]*)$", re.M)
for path in pathlib.Path("openapi").glob("model_*.go"):
    text = path.read_text()
    fixed = pat.sub(r'\1"\2"', text)
    if fixed != text:
        path.write_text(fixed)
PY
# Debug logging (Configuration.Debug) dumps headers only and masks credentials
# (COV15-08): bodies carry session ids, webhook secrets and realtime tickets.
python3 - <<'PY2'
import pathlib
p = pathlib.Path("openapi/client.go")
text = p.read_text()
for old, new in [
    ("httputil.DumpRequestOut(request, true)", "httputil.DumpRequestOut(request, false)"),
    ("httputil.DumpResponse(resp, true)", "httputil.DumpResponse(resp, false)"),
    ('log.Printf("\\n%s\\n", string(dump))', 'log.Printf("\\n%s\\n", redactDebugDump(dump))'),
]:
    if old not in text:
        raise SystemExit(f"post_generate: openapi/client.go no longer contains {old!r}")
    text = text.replace(old, new)
p.write_text(text)
PY2
# An enum value newer than this SDK is kept, not rejected (COV15-05): one new
# order status must not fail a whole page. IsValid() reports whether it is known.
python3 - <<'PY2'
import pathlib, re
pat = re.compile(r'\n\treturn fmt\.Errorf\("%\+v is not a valid (\w+)", value\)\n}')
repl = "\n\t// Unknown (newer) value: keep it; IsValid() reports false.\n\t*v = enumTypeValue\n\treturn nil\n}"
count = 0
for path in pathlib.Path("openapi").glob("model_*.go"):
    text = path.read_text()
    fixed, n = pat.subn(repl, text)
    if n:
        count += n
        path.write_text(fixed)
if count == 0:
    raise SystemExit("post_generate: no enum UnmarshalJSON found to relax")
PY2
# No JSON number passes through float64 (COV15-04): every generated decode goes through unmarshalExact
# (json_exact.go, a decoder with UseNumber), so a number inside an interface{} (event data, untyped rows,
# additionalProperties, metadata) is a json.Number with the exact digits.
python3 - <<'PY3'
import pathlib, re
total = 0
for name in pathlib.Path("openapi/.openapi-generator/FILES").read_text().split():
    if not name.endswith(".go"):
        continue
    path = pathlib.Path("openapi") / name
    text = path.read_text()
    fixed, n = re.subn(r"\bjson\.Unmarshal\(", "unmarshalExact(", text)
    if not n:
        continue
    total += n
    if not re.search(r"\bjson\.", fixed):
        fixed = fixed.replace('\t"encoding/json"\n', "", 1)
    path.write_text(fixed)
if total == 0:
    raise SystemExit("post_generate: no json.Unmarshal found to route through unmarshalExact")
PY3
python3 scripts/gen_root_aliases.py
mapfile -t files < <(grep '\.go$' openapi/.openapi-generator/FILES | sed 's#^#openapi/#'; echo webhook_event_types.go; echo openapi_aliases.go)
if command -v gofmt >/dev/null 2>&1; then
  gofmt -w "${files[@]}"
else
  docker run --rm -u "$(id -u):$(id -g)" -v "$ROOT:/w" -w /w golang:1.23 gofmt -w "${files[@]}"
fi
