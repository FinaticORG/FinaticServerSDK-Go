// Hand-written (not generated).

package finatic

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Finatic signs each delivery with HMAC-SHA256 over the exact raw request body,
// keyed with the endpoint signing secret (its UTF-8 bytes, used as-is), and
// sends "Finatic-Signature: sha256=<hex>" (mirrored as X-Finatic-Signature).
// The Finatic-Timestamp header is not signed, so the replay window is measured
// from the signed body's createdAt. Deliveries are at-least-once: deduplicate
// on eventId.

// DefaultWebhookTolerance is the default replay window.
const DefaultWebhookTolerance = 300 * time.Second

// Webhook verification failure reasons (WebhookVerificationError.Reason).
const (
	ReasonMissingSignature          = "missing_signature"
	ReasonInvalidSignatureFormat    = "invalid_signature_format"
	ReasonSignatureMismatch         = "signature_mismatch"
	ReasonInvalidPayload            = "invalid_payload"
	ReasonMissingTimestamp          = "missing_timestamp"
	ReasonTimestampOutsideTolerance = "timestamp_outside_tolerance"
)

// WebhookSignatureHeaders are checked in order.
var WebhookSignatureHeaders = []string{"Finatic-Signature", "X-Finatic-Signature"}

// GroupedSyncEventResources maps grouped-sync event types to their resource.
var GroupedSyncEventResources = map[string]string{
	"account.orders.updated":       "orders",
	"account.transactions.updated": "transactions",
}

var hexSHA256 = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

// WebhookVerificationError is returned when a delivery fails verification.
// Reason is a stable code (Reason* constants).
type WebhookVerificationError struct {
	Reason  string
	Message string
}

func (e *WebhookVerificationError) Error() string {
	return "finatic webhook: " + e.Reason + ": " + e.Message
}

func verifyErr(reason, format string, args ...interface{}) error {
	return &WebhookVerificationError{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// WebhookEvent is a verified delivery.
type WebhookEvent struct {
	FDXWebhookPayload
	// SyncSummary is the decoded data of grouped-sync events
	// (account.orders.updated / account.transactions.updated), else nil.
	SyncSummary *FDXSyncSummaryData
	// Raw is the exact body that was verified.
	Raw []byte
}

// IsKnownEventType reports whether EventType is in this SDK's contract.
func (e *WebhookEvent) IsKnownEventType() bool { return KnownWebhookEventTypes[e.EventType] }

type verifyOptions struct {
	tolerance time.Duration
	now       func() time.Time
}

// VerifyOption configures VerifyWebhook.
type VerifyOption func(*verifyOptions)

// WithTolerance sets the replay window (default 300s). 0 skips the window, for
// example when processing a manual redelivery; deduplicate on eventId either
// way.
func WithTolerance(d time.Duration) VerifyOption { return func(o *verifyOptions) { o.tolerance = d } }

// WithNow overrides the clock (tests).
func WithNow(now func() time.Time) VerifyOption { return func(o *verifyOptions) { o.now = now } }

// VerifyWebhookSignature reports whether signatureHeader ("sha256=<hex>")
// matches HMAC-SHA256(secret, rawBody), in constant time. It does not check the
// replay window; prefer VerifyWebhook.
func VerifyWebhookSignature(rawBody []byte, signatureHeader, secret string) bool {
	sig, ok := strings.CutPrefix(strings.TrimSpace(signatureHeader), "sha256=")
	if !ok || secret == "" || !hexSHA256.MatchString(sig) {
		return false
	}
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	return hmac.Equal(got, mac.Sum(nil))
}

// VerifyWebhook verifies a Finatic webhook delivery and returns the decoded
// event. rawBody must be the request body exactly as received (read it before
// any JSON decoding). header is the request header (http.Header; lookup is
// case-insensitive).
//
//	body, _ := io.ReadAll(r.Body)
//	event, err := finatic.VerifyWebhook(body, r.Header, os.Getenv("FINATIC_WEBHOOK_SECRET"))
//	var verr *finatic.WebhookVerificationError
//	if errors.As(err, &verr) { http.Error(w, verr.Reason, http.StatusBadRequest); return }
func VerifyWebhook(rawBody []byte, header http.Header, secret string, opts ...VerifyOption) (*WebhookEvent, error) {
	o := verifyOptions{tolerance: DefaultWebhookTolerance, now: time.Now}
	for _, opt := range opts {
		opt(&o)
	}
	if secret == "" {
		return nil, errors.New("finatic webhook: the endpoint signing secret is required")
	}
	signature := ""
	for _, name := range WebhookSignatureHeaders {
		if v := strings.TrimSpace(headerValue(header, name)); v != "" {
			signature = v
			break
		}
	}
	if signature == "" {
		return nil, verifyErr(ReasonMissingSignature, "Finatic-Signature header is missing")
	}
	hexSig, ok := strings.CutPrefix(signature, "sha256=")
	if !ok || !hexSHA256.MatchString(hexSig) {
		return nil, verifyErr(ReasonInvalidSignatureFormat, "Finatic-Signature must be sha256=<hex>")
	}
	if !VerifyWebhookSignature(rawBody, signature, secret) {
		return nil, verifyErr(ReasonSignatureMismatch, "webhook signature does not match")
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &fields); err != nil || fields == nil {
		return nil, verifyErr(ReasonInvalidPayload, "webhook body must be a JSON object")
	}
	if o.tolerance > 0 {
		var createdAtText string
		if raw, ok := fields["createdAt"]; !ok || json.Unmarshal(raw, &createdAtText) != nil {
			return nil, verifyErr(ReasonMissingTimestamp, "webhook body has no valid createdAt")
		}
		createdAt, err := parseInstant(createdAtText)
		if err != nil {
			return nil, verifyErr(ReasonMissingTimestamp, "webhook body has no valid createdAt")
		}
		skew := math.Abs(o.now().Sub(createdAt).Seconds())
		if skew > o.tolerance.Seconds() {
			return nil, verifyErr(ReasonTimestampOutsideTolerance,
				"webhook createdAt is %.0fs from now (tolerance %.0fs)", skew, o.tolerance.Seconds())
		}
	}

	event := &WebhookEvent{Raw: append([]byte(nil), rawBody...)}
	if err := json.Unmarshal(rawBody, &event.FDXWebhookPayload); err != nil {
		return nil, verifyErr(ReasonInvalidPayload, "signature is valid but the body does not match FDXWebhookPayload: %v", err)
	}
	if _, grouped := GroupedSyncEventResources[event.EventType]; grouped {
		summary, err := DecodeGroupedSyncWebhook(&event.FDXWebhookPayload)
		if err != nil {
			return nil, verifyErr(ReasonInvalidPayload, "invalid grouped-sync event: %v", err)
		}
		event.SyncSummary = summary
	}
	return event, nil
}

// DecodeGroupedSyncWebhook returns the typed sync summary of a grouped-sync
// event. It checks the event type, resource scope and count variant but does
// not authenticate the delivery; call VerifyWebhook first.
func DecodeGroupedSyncWebhook(event *FDXWebhookPayload) (*FDXSyncSummaryData, error) {
	expected, ok := GroupedSyncEventResources[event.EventType]
	if !ok {
		return nil, fmt.Errorf("%q is not a grouped-sync event", event.EventType)
	}
	if event.Resource.ResourceType != expected {
		return nil, errors.New("grouped event resourceType does not match eventType")
	}
	if event.Resource.GetAccountId() == "" || event.Resource.GetGrantId() == "" {
		return nil, errors.New("grouped event resource requires accountId and grantId")
	}
	if event.Data == nil {
		return nil, errors.New("grouped-sync event has no data object")
	}
	raw, err := json.Marshal(event.Data)
	if err != nil {
		return nil, err
	}
	var summary FDXSyncSummaryData
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&summary); err != nil {
		return nil, fmt.Errorf("invalid grouped-sync data: %w", err)
	}
	var counts map[string]json.RawMessage
	countsRaw, _ := json.Marshal(event.Data["changeCounts"])
	_ = json.Unmarshal(countsRaw, &counts)
	_, hasFills := counts["fillsCreated"]
	if event.EventType == "account.orders.updated" && !hasFills {
		return nil, errors.New("account.orders.updated requires changeCounts.fillsCreated")
	}
	if event.EventType == "account.transactions.updated" && hasFills {
		return nil, errors.New("account.transactions.updated must not include changeCounts.fillsCreated")
	}
	return &summary, nil
}

func parseInstant(text string) (time.Time, error) {
	text = strings.TrimSpace(text)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04:05.999999999-07:00"} {
		if t, err := time.Parse(layout, text); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid instant %q", text)
}
