# Changelog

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
