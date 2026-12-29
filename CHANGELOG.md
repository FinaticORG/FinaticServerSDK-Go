# Changelog

## 0.10.0

### Features

- **spec:** regenerate from FinaticAPI 685fb72d5c0c

## 0.9.0

### Features

- **spec:** regenerate from FinaticAPI 6de5e3eb6fa5

### Fixes

- **spec:** accept a null order leg quantity (#101)

## 0.8.0

### Features

- **spec:** regenerate from FinaticAPI 580bed432293
- **spec:** regenerate from FinaticAPI eb5941eb6a24
- **spec:** regenerate from FinaticAPI b899401e433d

## 0.7.0

### Features

- **spec:** regenerate from FinaticAPI d3de7052fb65 (#81)

## 0.6.0

### Features

- **spec:** regenerate from FinaticAPI 0876fb6c55d9
- **spec:** regenerate from FinaticAPI 82fae9500460

### Other changes

- re-pin sdk-tooling to 2fbe51f (#75)

## 0.5.0

### Breaking changes

- **sdk:** no JSON number through float64 in untyped data, decimal conformance vectors (COV15-04) (#55)

### Features

- **spec:** regenerate from FinaticAPI 4c04e6b51d19 (#65)
- **spec:** regenerate from FinaticAPI 236160a5eae0 (#57)
- **webhooks:** signature v2 (signed send time), multi-secret verify, drop summary events (#44)
- **spec:** regenerate from FinaticAPI 18aca0457a39
- **spec:** regenerate from FinaticAPI 8c5baeb53037
- **spec:** regenerate from FinaticAPI a48f378d79fa (#40)
- **spec:** regenerate from FinaticAPI 60f1d6f0f2dc (#38)
- **spec:** regenerate from FinaticAPI 8924fc98946d (#32)
- **spec:** regenerate from FinaticAPI 331e51abaa99 (#31)

### Fixes

- **realtime:** send ticket as first auth message, not in URL (OUT-20) (#49)
- redact secrets, keep unknown enums, wire-name order docs, strict pagination (COV15 hand-written) (#54)
- **models:** numbers are exact Decimal, not float64; regenerate from API develop; lenient webhook verify (COV15-03/04/07/30) (#53)

### Other changes

- Sync main into develop before release (12-21) (#66)
- re-pin shared .github workflows to main d0e7a15 (#64)
- move the generated client into the openapi sub-package; root re-exports it via aliases (#63)
- structure cleanup (linguist-generated, hand-written table, workflow test out of tests/) (#62)
- **conformance:** run the shared pagination vectors (SDK-CL8) (#61)
- architecture overview, how we work, docs checklist (#60)
- coverage floor just under current actual (COV-22) (#59)
- **realtime:** block socket writes only after the auth frame is written (flaky on go stable) (#58)
- **security:** drop .gitleaksignore (shared allowlist reached .github main) (#52)
- **ci:** re-pin sdk-tooling to .github 6ba4153 (realtime conformance, gitleaks test-data allowlist) (#51)
- **realtime:** run the client against the shared protocol simulator (SDK-F5 / SDK-CL15) (#50)
- check the conformance vector copy in CI (conformance_dir) (#48)
- **conformance:** shared cross-SDK vectors + fixes (AssetTypes, error category/retryable, unified error builder, NewIdempotencyKey) (#47)
- **tooling:** shared sdk-tooling, thin workflows, one release system (#46)
- the API contract is the one owner of this SDK's surface (#45)
- **spec:** fail curation if a broker-credential route or model survives
- **spec:** name analytics and holdings operations (#39)
- **spec-sync:** regenerate only when the FinaticAPI spec hash changed (#35)
- spec-sync starts CI, auto-merges and closes superseded regen PRs

### Notes

- **Structure (non-breaking):** the generated client (`api_*.go`, `model_*.go`, `client.go`, `configuration.go`, `utils.go`, `response.go`) moved from the repository root into the `openapi/` sub-package (`github.com/FinaticORG/FinaticServerSDK-Go/openapi`), together with `Decimal` and the number-exact JSON decoder. The root package re-exports every name through generated aliases (`type Account = openapi.Account`, constants, constructors), so existing `finatic.X` imports and code keep compiling and `finatic.X` and `openapi.X` are the same type. New code may import `openapi` directly. `scripts/generate.sh` and the drift check now write to `openapi/`. No migration needed; the only visible change is that `go doc` for generated names shows the alias.

- **BREAKING (decimals, COV15-04):** no JSON number passes through `float64` any more. Every generated decode (`client.go`, models, nullable wrappers) goes through `unmarshalExact`, a decoder with `UseNumber`, so a number inside an `interface{}` (webhook `event.Data`, realtime `Event.Data` and `Raw`-fallback decode, untyped rows, `AdditionalProperties`, metadata, `Meta`) is a `json.Number` with the exact digits instead of a `float64`; code that type-asserted `float64` there must read `json.Number` (`.String()` or `big.Rat`). Typed fields were already `Decimal`. The shared vectors `testdata/conformance/decimal.json` run through REST (typed and untyped), webhook, realtime and order-body paths. Tooling is pinned to the merged `.github` #49 sha (ca4c809).
- **Feature (decimals, COV15-04):** order inputs accept a native `float64`/`float32` for compatibility. It is converted with its shortest round-trip digits in plain notation (`0.1` -> `0.1`, `5.0` -> `5`, `1e-7` -> `0.0000001`) and sent as an exact JSON number, also inside nested legs; `NaN`/`Inf` make `PlaceOrder`/`ModifyOrder` return an error. `finatic.DecimalFromFloat` exposes the conversion. Not breaking.
- **Feature (webhooks):** signature v2. `Finatic-Signature-Timestamp` + `Finatic-Signature-V2` sign `<send time>.<body>`; the replay window is measured on the signed send time (not the body `createdAt`), so late deliveries verify. v1-only deliveries still verify (no freshness check). `VerifyWebhookSecrets` accepts several secrets for rotation.
- **BREAKING (webhooks):** the summary events `account.orders.updated` and `account.transactions.updated` are no longer in the event catalog; use the per-item `order.*` / `account.transaction.created` events. `account.risk.updated` is now in the catalog.
- **Fix (models):** every number in the generated models (quantities, prices, commissions, balances, P&L) is now `finatic.Decimal`, the exact decimal text, instead of `float64`. It reads a JSON number or a decimal string and writes a plain JSON number; use `Rat()` for exact math. Money unions (`Quantity1`, `Price`, ...) keep their shape, with the value in `.Decimal`. Query parameters such as `riskFreeRate` are no longer formatted at 32-bit precision.
- **BREAKING (models):** `float64` fields and setters take `Decimal`.
- **Fix (webhooks):** `VerifyWebhook` no longer rejects a validly signed delivery whose data shape is unknown. **BREAKING:** the API dropped grouped-sync summaries, so `DecodeGroupedSyncWebhook`, `GroupedSyncEventResources` and `WebhookEvent.SyncSummary` are removed. Signature verification is unchanged.
- **Spec:** regenerated from FinaticAPI develop: adds `CreateConnectLink`, `RotateWebhookSecret`, `ResumeWebhookSubscription`, `ListWebhookRedeliveries`, `CreateWebhookRedelivery`, `GetWebhookRedelivery`. **BREAKING:** removes `CompanyAPI` (mt-ingest-host) and `IterateAccountResource`, both removed from the API. List `meta` is the typed `PageMeta`; `finatic.MetaOf(s.Meta)` gives the map a `Page` carries.
- **Security (debug):** `Configuration.Debug` logs headers only, with `X-Api-Key`, `X-Session-Id`, `Authorization` and cookies masked. Request and response bodies (session ids, webhook secrets, realtime tickets) are no longer logged.
- **Security:** `Client` and `Session` print no secrets with `%v`, `%+v`, `%#v` or `%s` (the API key, session id and raw session response are redacted). An invalid portal URL error no longer quotes the URL.
- **Fix (models):** an enum value newer than this SDK (a new order status, order type or asset type) is kept instead of failing the whole response; `IsValid()` reports whether the value is known.
- **Fix (orders):** docs and tests use the wire fields `orderQty`, `action`, `price` and `stopPrice` (modify examples used `limitPrice`, which the API does not accept). A known `assetType`, including the uppercase read-model names (`EQUITY`, `OPTION`), is sent as the lowercase wire value. `PlaceOrder` and `ModifyOrder` take `finatic.WithOrderBroker(id)` for the optional broker hint.
- **BREAKING (pagination):** when `has_more` is true but the cursor is missing, repeats any earlier page (including A-B-A loops) or the offset does not advance, `Paginate` and the `Iterate*` helpers now yield an error wrapping `ErrPaginationCursor` instead of stopping silently with a truncated list. That error also wraps an `*APIError` with `Code` `PAGINATION_STALLED` (`CodePaginationStalled`), the code shared by every Finatic SDK (SDK-CL8).
- **Fix (retry):** `Retry-After` delta-seconds must be digits (with an optional fraction); `NaN`, `Inf`, exponents and signs are ignored, and a huge value no longer overflows the wait. `WithTimeout` is documented as a total limit that includes retries.
- **Fix (realtime):** events without an `eventId` are no longer dropped as duplicates. After 5 failed connection attempts in a row, `OnError` gets a `connect_failed` error (retrying continues). Socket writes no longer hold the client lock, so a slow write does not stall reads, pings, `Subscribe` or `Close`; queued frames are flushed before the socket closes.

## 0.4.1

### Fixes

- **sdk:** extract field from error.details.errors[].loc; correct order sample

## 0.4.0

### Features

- **sdk:** helper-layer parity (generic Paginate, APIError.Field, realtime client)

## 0.3.0

### Features

- **spec:** regenerate from FinaticAPI 3c69819a995e

## 0.2.0

### Features

- **spec:** regenerate from FinaticAPI 6e52f604; infer environment from key prefix

### Fixes

- **mock:** include required syncStatus in account mock
- **ci:** remove unconditional dependency auto-enable (#12)
- **ci:** stage release and spec-sync changes with plain git add -A

## 0.1.1

### Other changes

- license the SDK under Apache-2.0

### Notes

- Licensed under the Apache License, Version 2.0 (was a proprietary license
  that forbade publishing to package registries). Adds a NOTICE file.

## 0.1.0

First release of the Go server SDK, at parity with the Python and Node server
SDKs.

### Features

- Generated client for the curated FinaticAPI server surface (38 operations:
  sessions, accounts, orders, fills, positions, balances, transactions, account
  grants, integrations, user lifecycle, webhook subscriptions) from
  FinaticORG/FinaticAPI@fd1d64a with openapi-generator 7.18.0.
- `finatic.New` client with `GetToken`, `StartSession` (reports
  `Authenticated`, `Status`, `ProvidedUserIDRejected`,
  `PortalConnectionManagementPending`), `GetPortalURL` with Connect options,
  and `Context` for calling generated operations with the session.
- `VerifyWebhook`: HMAC-SHA256 over the raw body (`Finatic-Signature` /
  `X-Finatic-Signature: sha256=<hex>`), constant-time compare, replay window on
  the signed `createdAt` (300 s default), stable failure reasons, grouped-sync
  summaries decoded into `SyncSummary`, newer event types accepted. Verified
  against the sender-signed fixtures shared with the Python and Node SDKs.
- Retries for idempotent requests (GET/HEAD/OPTIONS, writes with an
  `Idempotency-Key`) on 429/502/503/504 and connection errors, full-jitter
  backoff, `Retry-After` honored up to 60 s. `WithMaxRetries` /
  `FINATIC_MAX_RETRIES`.
- Pagination iterators: `IterateOrders`, `IteratePositions`,
  `IterateBalances`, `IterateTransactions`, `IterateAccountResource`
  (page tokens) and `IterateOrderFills` (offsets).
- `PlaceOrder` / `ModifyOrder` / `CancelOrder` with a required idempotency key;
  `finatic.Order` sends standard and provider-specific fields unchanged.
- `X-Finatic-SDK: finatic-server-go/<version>` on every request.
