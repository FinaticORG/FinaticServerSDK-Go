package finatic

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"
)

type signatureFixtures struct {
	Secret   string `json:"secret"`
	Fixtures []struct {
		Name      string            `json:"name"`
		Body      string            `json:"body"`
		Headers   map[string]string `json:"headers"`
		CreatedAt string            `json:"createdAt"`
	} `json:"fixtures"`
}

func loadFixtures(t *testing.T) signatureFixtures {
	t.Helper()
	raw, err := os.ReadFile("tests/fixtures/webhook-signature-fixtures.json")
	if err != nil {
		t.Fatal(err)
	}
	var f signatureFixtures
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Fixtures) == 0 {
		t.Fatal("no fixtures")
	}
	return f
}

func headerOf(m map[string]string) http.Header {
	h := http.Header{}
	for k, v := range m {
		h[k] = []string{v} // not canonicalized on purpose
	}
	return h
}

func atCreated(t *testing.T, createdAt string, offset time.Duration) VerifyOption {
	t.Helper()
	at, err := parseInstant(createdAt)
	if err != nil {
		t.Fatal(err)
	}
	return WithNow(func() time.Time { return at.Add(offset) })
}

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func reason(err error) string {
	var verr *WebhookVerificationError
	if errors.As(err, &verr) {
		return verr.Reason
	}
	return ""
}

func TestVerifyWebhookSenderFixtures(t *testing.T) {
	f := loadFixtures(t)
	for _, fx := range f.Fixtures {
		t.Run(fx.Name, func(t *testing.T) {
			event, err := VerifyWebhook([]byte(fx.Body), headerOf(fx.Headers), f.Secret, atCreated(t, fx.CreatedAt, 0))
			if err != nil {
				t.Fatalf("sender-signed fixture rejected: %v", err)
			}
			if event.EventId == "" || event.EventType == "" {
				t.Fatalf("event not decoded: %+v", event)
			}
			if !event.IsKnownEventType() {
				t.Fatalf("%s should be a known event type", event.EventType)
			}
			if _, grouped := GroupedSyncEventResources[event.EventType]; grouped && event.SyncSummary == nil {
				t.Fatal("grouped-sync event has no SyncSummary")
			}
			if !VerifyWebhookSignature([]byte(fx.Body), fx.Headers["Finatic-Signature"], f.Secret) {
				t.Fatal("VerifyWebhookSignature rejected the fixture")
			}
		})
	}
}

func TestVerifyWebhookMirroredHeaderOnly(t *testing.T) {
	f := loadFixtures(t)
	fx := f.Fixtures[0]
	h := http.Header{"x-finatic-signature": {fx.Headers["X-Finatic-Signature"]}}
	if _, err := VerifyWebhook([]byte(fx.Body), h, f.Secret, atCreated(t, fx.CreatedAt, 0)); err != nil {
		t.Fatalf("X-Finatic-Signature alone should verify: %v", err)
	}
}

func TestVerifyWebhookRejections(t *testing.T) {
	f := loadFixtures(t)
	fx := f.Fixtures[0]
	now := atCreated(t, fx.CreatedAt, 0)
	cases := []struct {
		name   string
		body   string
		header http.Header
		secret string
		opts   []VerifyOption
		want   string
	}{
		{"tampered body", fx.Body + " ", headerOf(fx.Headers), f.Secret, []VerifyOption{now}, ReasonSignatureMismatch},
		{"wrong secret", fx.Body, headerOf(fx.Headers), f.Secret + "x", []VerifyOption{now}, ReasonSignatureMismatch},
		{"missing header", fx.Body, http.Header{}, f.Secret, []VerifyOption{now}, ReasonMissingSignature},
		{"no prefix", fx.Body, http.Header{"Finatic-Signature": {fx.Headers["Finatic-Signature"][7:]}}, f.Secret, []VerifyOption{now}, ReasonInvalidSignatureFormat},
		{"short hex", fx.Body, http.Header{"Finatic-Signature": {"sha256=abcd"}}, f.Secret, []VerifyOption{now}, ReasonInvalidSignatureFormat},
		{"replay too old", fx.Body, headerOf(fx.Headers), f.Secret, []VerifyOption{atCreated(t, fx.CreatedAt, 301*time.Second)}, ReasonTimestampOutsideTolerance},
		{"from the future", fx.Body, headerOf(fx.Headers), f.Secret, []VerifyOption{atCreated(t, fx.CreatedAt, -301*time.Second)}, ReasonTimestampOutsideTolerance},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := VerifyWebhook([]byte(tc.body), tc.header, tc.secret, tc.opts...)
			if got := reason(err); got != tc.want {
				t.Fatalf("reason = %q (err %v), want %q", got, err, tc.want)
			}
		})
	}
}

func TestVerifyWebhookToleranceWindow(t *testing.T) {
	f := loadFixtures(t)
	fx := f.Fixtures[0]
	if _, err := VerifyWebhook([]byte(fx.Body), headerOf(fx.Headers), f.Secret, atCreated(t, fx.CreatedAt, 299*time.Second)); err != nil {
		t.Fatalf("inside default window: %v", err)
	}
	if _, err := VerifyWebhook([]byte(fx.Body), headerOf(fx.Headers), f.Secret, WithTolerance(0)); err != nil {
		t.Fatalf("tolerance 0 skips the window: %v", err)
	}
	_, err := VerifyWebhook([]byte(fx.Body), headerOf(fx.Headers), f.Secret, WithTolerance(10*time.Second), atCreated(t, fx.CreatedAt, 11*time.Second))
	if reason(err) != ReasonTimestampOutsideTolerance {
		t.Fatalf("custom tolerance not applied: %v", err)
	}
}

func TestVerifyWebhookUnknownEventTypeAccepted(t *testing.T) {
	secret := "whsec_test"
	body := `{"companyAccountId":"c","createdAt":"2026-12-12T15:04:05Z","environment":"live","eventId":"evt_1","eventType":"account.future.thing","resource":{"resourceId":"r","resourceType":"x"},"newField":1}`
	event, err := VerifyWebhook([]byte(body), http.Header{"Finatic-Signature": {sign(secret, body)}}, secret, WithTolerance(0))
	if err != nil {
		t.Fatal(err)
	}
	if event.IsKnownEventType() {
		t.Fatal("future event type reported as known")
	}
	if event.AdditionalProperties["newField"] == nil {
		t.Fatal("unknown field dropped")
	}
}

func TestVerifyWebhookInvalidPayloadAndTimestamp(t *testing.T) {
	secret := "whsec_test"
	for name, tc := range map[string]struct{ body, want string }{
		"not json":     {`not json`, ReasonInvalidPayload},
		"array":        {`[1,2]`, ReasonInvalidPayload},
		"no createdAt": {`{"eventId":"e"}`, ReasonMissingTimestamp},
		"bad model":    {`{"createdAt":"2026-12-12T15:04:05Z","eventId":"e"}`, ReasonInvalidPayload},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := VerifyWebhook([]byte(tc.body), http.Header{"Finatic-Signature": {sign(secret, tc.body)}}, secret,
				WithNow(func() time.Time { return time.Date(2026, 12, 12, 15, 4, 5, 0, time.UTC) }))
			if reason(err) != tc.want {
				t.Fatalf("reason = %q (%v), want %q", reason(err), err, tc.want)
			}
		})
	}
	if _, err := VerifyWebhook([]byte(`{}`), http.Header{}, ""); err == nil {
		t.Fatal("empty secret must fail")
	}
}

func TestDecodeGroupedSyncRequiresFillsForOrders(t *testing.T) {
	secret := "whsec_test"
	body := `{"companyAccountId":"c","createdAt":"2026-12-12T15:04:05Z","environment":"live","eventId":"evt_1","eventType":"account.orders.updated","resource":{"accountId":"a","grantId":"g","resourceId":"r","resourceType":"orders"},"data":{"batchId":"b","origin":"poll","completedAt":"2026-12-12T15:04:05Z","changeCounts":{"created":1,"updated":0,"deleted":0,"unchanged":0},"result":{"resourceUrl":"/api/v1/accounts/a/orders","cursor":"c"}}}`
	_, err := VerifyWebhook([]byte(body), http.Header{"Finatic-Signature": {sign(secret, body)}}, secret, WithTolerance(0))
	if reason(err) != ReasonInvalidPayload {
		t.Fatalf("orders summary without fillsCreated: %v", err)
	}
}
