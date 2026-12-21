# Finatic Server SDK (Go)

Go SDK for embedding Finatic in **your backend**. Keep the company API key on
the server. Mint a 90-second one-time token for a Client SDK (browser or
mobile), or start a session and redirect to Connect.

## Install

```bash
go get github.com/FinaticORG/FinaticServerSDK-Go
```

Requires Go 1.23 or newer (iterators use `range`-over-func). The only
dependency is `github.com/coder/websocket`, used by the beta realtime client.

## Create a client

```go
import finatic "github.com/FinaticORG/FinaticServerSDK-Go"

ctx := context.Background()
client := finatic.New(os.Getenv("FINATIC_API_KEY"),
	finatic.WithEnvironment(finatic.EnvironmentSandbox))

// Client SDK (browser/mobile): 90-second token. Never send the API key to a device.
token, err := client.GetToken(ctx)

// Redirect flow: start a session first (GetPortalURL requires it).
_, err = client.StartSession(ctx, "")
portalURL, err := client.GetPortalURL(ctx, finatic.PortalOptions{Mode: "dark"})

// After account.grant.created, start a session for that portal user, then read.
session, err := client.StartSession(ctx, "user-from-connect-onSuccess")
if !session.Authenticated {
	return fmt.Errorf("session is %s", session.Status)
}
accounts, _, err := client.API.AccountsAPI.ListAccounts(client.Context(ctx)).Execute()
for position, err := range client.IteratePositions(ctx, accountID, 0) {
	// ...
}
```

Runnable versions: [`examples/quickstart`](examples/quickstart/main.go) and
[`examples/webhook`](examples/webhook/main.go).

Options: `WithBaseURL`, `WithEnvironment`, `WithMaxRetries`, `WithTimeout`
and `WithHTTPClient`.

## Sandbox vs live

The environment is chosen in this order: `WithEnvironment(...)`, then the
`FINATIC_API_ENVIRONMENT` variable, then the key prefix (`fntc_sandbox_` keys
use Finatic synthetic data, `sandbox`), otherwise `live`. It is sent as
`X-Finatic-Environment`, and `client.Environment()` returns what was
detected. Broker paper/sim accounts stay `live`.

## Auth model

| Credential | Where it lives | Used for |
|------------|----------------|----------|
| Company API key (`x-api-key`) | Your backend only | `GetToken`, `StartSession`, company session routes |
| One-time token | Handed to a Client SDK, 90-second TTL | `POST /api/v1/session/start` |
| Session id (`x-session-id`) | Held by the client after `StartSession` | Account-scoped reads and orders |

`StartSession` reports `Authenticated` separately from success: account reads
need an `active` session that carries the server-authoritative user id. The
result also exposes `Status`, `ProvidedUserIDRejected` and
`PortalConnectionManagementPending`.

Every generated operation is available on `client.API` (for example
`client.API.AccountsAPI.GetOrderSchemas`). Pass `client.Context(ctx)` so it
authenticates with the current session.

## Place an order (idempotency key)

Fetch the broker schema (`client.API.AccountsAPI.GetOrderSchemas`), then send
an idempotent command. `finatic.Order` is a free-form map: standard and
provider-specific fields are sent as given. Send prices and quantities as
decimal strings so they stay exact. `finatic.WithOrderBroker("alpaca")` adds the
optional broker hint.

```go
result, err := client.PlaceOrder(ctx, accountID,
	finatic.Order{"symbol": "AAPL", "assetType": "equity", "orderType": "limit", "action": "buy", "orderQty": "1", "price": "190.50", "timeInForce": "day"},
	"partner-order-123") // Idempotency-Key, required
// Modify sends only the changed fields, with their wire names: orderQty, price, stopPrice, timeInForce.
_, err = client.ModifyOrder(ctx, accountID, orderID, finatic.Order{"price": "10.50", "orderQty": "2"}, "partner-modify-1")
_, err = client.CancelOrder(ctx, accountID, orderID, "partner-cancel-1")
```

The idempotency key makes order commands safe to retry.

### Decimals, never float64

Money, price, quantity, balance, fee and rate values never pass through `float64`, in either direction.
Every number in a generated model is a `finatic.Decimal` (the exact text; `Rat()` for exact arithmetic).
A number inside untyped data (`event.Data`, realtime `Event.Data`, untyped rows, `AdditionalProperties`,
metadata) is a `json.Number` holding the exact digits: read it with `.String()` or `big.Rat`, not `.Float64()`.
Write order prices and quantities as `finatic.Decimal` or decimal strings (`finatic.Decimal("187.25")`,
`"190.50"`): the SDK sends the digits you give it. A native `float64`/`float32` is still accepted for
compatibility and converted by its shortest round-trip digits (`0.1` is sent as `0.1`, never its binary expansion;
`finatic.DecimalFromFloat` does the same); `NaN` and `Inf` are rejected. `0.1 + 0.2` is still `0.30000000000000004`
as a float, so build sums with `Decimal`/`big.Rat`.

## Embed Connect

Connect is the hosted flow at `finatic.dev/connect`. `GetPortalURL` returns the
URL for the current session; `PortalOptions` sets `Theme`/`CustomTheme`,
`Brokers`, `Kind` (`broker`/`exchange`), `AssetClasses`, `Capabilities`,
`Stage`, `Email` and `Mode`. Treat the full URL as secret. Wait for the
`account.grant.created` webhook (or poll accounts on an active session) before
account-scoped reads.

## Verify a webhook

Every delivery carries `Finatic-Signature: sha256=<hex>` (also sent as
`X-Finatic-Signature`): HMAC-SHA256 of the exact raw request body, keyed with
your endpoint's signing secret as given (its UTF-8 bytes; do not hex-decode
it). `VerifyWebhook` checks it in constant time, checks the signed `createdAt`
against a replay window (default 300 seconds), and returns the decoded event:

```go
body, _ := io.ReadAll(r.Body)
event, err := finatic.VerifyWebhook(body, r.Header, os.Getenv("FINATIC_WEBHOOK_SECRET"))
var verr *finatic.WebhookVerificationError
if errors.As(err, &verr) {
	http.Error(w, verr.Reason, http.StatusBadRequest) // e.g. signature_mismatch
	return
}
if alreadyProcessed(event.EventId) {
	return
}
fmt.Println(event.EventType, event.EventId)
```

- Pass the raw body bytes, never a re-encoded struct: re-serializing cannot
  reproduce the signed bytes.
- **Deduplicate on `eventId`.** Delivery is at-least-once: retries and
  redeliveries send the same `eventId` and `createdAt`.
- **Signature v2 and the replay window.** Each delivery carries
  `Finatic-Signature-Timestamp` (Unix seconds of the send attempt) and
  `Finatic-Signature-V2: v2=<hex>`, an HMAC-SHA256 over `<timestamp>.<raw body>`.
  The window (default 300 s, `finatic.WithTolerance`) is measured on that signed
  send time, never on the event time, so a late or backlog delivery after your
  outage still verifies. `WithTolerance(0)` skips the window. A delivery with only
  the v1 `Finatic-Signature` header (`sha256=<hex>` over the raw body) is still
  verified, without a freshness check; rely on `eventId` deduplication.
  The `Finatic-Timestamp` header is the event time and is unsigned.
- **Secret rotation.** `finatic.VerifyWebhookSecrets(body, r.Header, []string{newSecret, oldSecret})`
  accepts a delivery signed by any listed secret.
- Failure reasons are stable: `missing_signature`, `invalid_signature_format`,
  `signature_mismatch`, `invalid_payload`, `timestamp_outside_tolerance`.
- An `eventType` newer than this SDK is accepted (`event.IsKnownEventType()`
  is then false); `event.Data` holds the body data whatever its shape.
  There are no summary events: one webhook per order (`order.*`), and the first sync sends `account.sync.succeeded`.

The tests verify deliveries signed by the Finatic webhook sender
(`tests/fixtures/webhook-signature-fixtures.json`, shared byte-for-byte with all
server SDKs).

## Errors and retries

API error envelopes come back as `*finatic.APIError` (`StatusCode`, `Code`,
`Message`, `TraceID`) from the helper methods; generated calls return
`*finatic.GenericOpenAPIError` with the raw body.

Requests are retried on 429/502/503/504 and connection errors: GET/HEAD/OPTIONS
always, writes only when they carry an `Idempotency-Key`. Writes without one
are never retried. Backoff is exponential with full jitter (0.5 s base, 8 s
cap) and `Retry-After` is honored up to 60 seconds; a longer `Retry-After`
returns the response. Configure with `finatic.WithMaxRetries(n)` or
`FINATIC_MAX_RETRIES` (default 3; `0` disables). `WithHTTPClient` wraps your
client's transport rather than replacing it.

## Paginate

```go
for order, err := range client.IterateOrders(ctx, "acct_123", 0) {
	if err != nil {
		return err
	}
	fmt.Println(order.OrderId)
}
```

`finatic.Paginate` turns any generated list call into a lazy iterator. Your
closure fetches one page for the given cursor and returns the rows and
`meta`; it follows `next_page_token` or `next_offset`:

```go
rows := finatic.Paginate(func(c finatic.Cursor) (finatic.Page[finatic.FDXBrokerOrder], error) {
	req := client.API.AccountsAPI.ListOrders(client.Context(ctx), accountID)
	if c.Token != "" {
		req = req.PageToken(c.Token)
	}
	resp, httpResp, err := req.Execute()
	if err != nil {
		return finatic.Page[finatic.FDXBrokerOrder]{}, finatic.AsAPIError(err, httpResp)
	}
	s := resp.GetSuccess()
	return finatic.Page[finatic.FDXBrokerOrder]{Rows: s.Data, Meta: finatic.MetaOf(s.Meta)}, nil
})
for order, err := range rows { /* ... */ }
```

The ready-made `IterateOrders`, `IteratePositions`, `IterateBalances` and `IterateTransactions`
follow `meta.next_page_token`;
`IterateOrderFills` follows `meta.next_offset`. When `has_more` is true but the
cursor is missing, repeats an earlier page or does not advance, the iterator
yields an error wrapping `finatic.ErrPaginationCursor` instead of returning a
truncated list; `errors.As` finds an `*APIError` in it with `Code == finatic.CodePaginationStalled`
(`PAGINATION_STALLED`, the same code in every Finatic SDK).

## Realtime (beta)

Realtime is rolling out and may not be enabled on every environment yet. Use
it for live screens; keep webhooks for your backend and REST for the first
load and for recovery after a resume gap. It needs a started session.

```go
rt, err := client.Realtime()
if err != nil {
	return err
}
rt.OnResumeGap(func(gap finatic.RealtimeResumeGap) { /* reload state through REST */ })
rt.OnError(func(e *finatic.RealtimeError) { log.Println(e) })
unsubscribe := rt.Subscribe(
	finatic.SubscribeOptions{Events: []string{"order.created"}},
	func(m finatic.RealtimeMessage) { fmt.Println(m.Event.EventType, m.Event.EventId) })
defer unsubscribe()
```

One socket is shared by all subscriptions. It fetches a fresh ticket on every
connect, sends a ping every heartbeat (30 s by default), reconnects with
full-jitter backoff (0.5 s base, 30 s cap), resumes from the last sequence and
drops duplicate events. `rt.Status()`, `rt.OnStatusChange` and `rt.Close()`
report and end the connection. Pass `finatic.WithSocketDialer` to use another
WebSocket library.

## SDK identification

Each request sends `X-Finatic-SDK: finatic-server-go/<version>` so Finatic can
tell which SDK versions are in use. It carries no user data.

## Package layout

| Path | Role |
|------|------|
| `finatic.go`, `orders.go`, `transport.go`, `pagination.go`, `webhook.go`, `version.go` | Hand-written client, retries, iterators, webhook verification |
| `openapi/` | Generated from the FinaticAPI OpenAPI contract (openapi-generator 7.18.0): `api_*.go`, `model_*.go`, `client.go`, `configuration.go`, plus the hand-written `decimal.go`, `json_exact.go`, `redact.go` they depend on |
| `openapi_aliases.go` | Generated by `scripts/gen_root_aliases.py`: re-exports every `openapi` name from the root package, so `finatic.FDXBrokerPosition` and `openapi.FDXBrokerPosition` are the same type |
| `spec/` | Pinned FinaticAPI artifact (+ sha256 provenance) and the curated server spec |
| `scripts/` | `generate.sh`, `tooling.sh` (shared sdk-tooling: curate, drift, pull, version, changelog) |

## Hand-written vs generated files

| Kind | Files |
|------|-------|
| Hand-written (edit these) | `finatic.go` (entry point), `orders.go`, `transport.go`, `pagination.go`, `webhook.go`, `webhook_event_types.go`, `realtime.go`, `decimal.go`, `errors.go`, `json_exact.go`, `redact.go`, `version.go`, and their `*_test.go` |
| Generated from the FinaticAPI OpenAPI contract (do not edit; regenerate with `scripts/generate.sh`) | `api_*.go`, `model_*.go`, `client.go`, `configuration.go`, `response.go`, `utils.go` |
| Pinned spec | `spec/` (artifact, provenance, curated server spec) |

`.gitattributes` marks the generated paths `linguist-generated`, so GitHub collapses them in diffs and leaves them out of language statistics. Keep it in step with this table when generated paths change.

## Common commands

| Task | Command |
|------|---------|
| Test | `go test -race ./...` |
| Regenerate | `scripts/generate.sh` (needs Docker) |
| Drift check | `scripts/tooling.sh check_drift` |
| Smoke vs mock | `mock/run.sh server && go run ./examples/smoke` |

## Documentation

- Quick start: https://finatic.dev/docs/quick-start/quick-start
- Embed Connect: https://finatic.dev/docs/quick-start/account-grants
- API reference: https://finatic.dev/docs/api-reference
- OpenAPI: https://finatic.dev/openapi.json
- Python SDK: https://github.com/FinaticORG/FinaticServerSDK-Python
- Node SDK: https://github.com/FinaticORG/FinaticServerSDK-Node

## License

Licensed under the [Apache License, Version 2.0](LICENSE). See [NOTICE](NOTICE).
The license covers this SDK only; use of the Finatic API and service is subject
to Finatic's terms of service.
