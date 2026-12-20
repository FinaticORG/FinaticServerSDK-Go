# Changelog

## Unreleased

- **Fix (models):** every number in the generated models (quantities, prices, commissions, balances, P&L) is now `finatic.Decimal`, the exact decimal text, instead of `float64`. It reads a JSON number or a decimal string and writes a plain JSON number; use `Rat()` for exact math. Money unions (`Quantity1`, `Price`, ...) keep their shape, with the value in `.Decimal`. Query parameters such as `riskFreeRate` are no longer formatted at 32-bit precision.
- **BREAKING (models):** `float64` fields and setters take `Decimal`.
- **Fix (webhooks):** `VerifyWebhook` no longer rejects a validly signed delivery whose data shape is unknown. **BREAKING:** the API dropped grouped-sync summaries, so `DecodeGroupedSyncWebhook`, `GroupedSyncEventResources` and `WebhookEvent.SyncSummary` are removed. Signature verification is unchanged.
- **Spec:** regenerated from FinaticAPI develop: adds `CreateConnectLink`, `RotateWebhookSecret`, `ResumeWebhookSubscription`, `ListWebhookRedeliveries`, `CreateWebhookRedelivery`, `GetWebhookRedelivery`. **BREAKING:** removes `CompanyAPI` (mt-ingest-host) and `IterateAccountResource`, both removed from the API. List `meta` is the typed `PageMeta`; `finatic.MetaOf(s.Meta)` gives the map a `Page` carries.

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
