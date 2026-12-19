// Hand-written (not generated).

package finatic

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Finatic signs each delivery two ways. v1: "Finatic-Signature: sha256=<hex>",
// HMAC-SHA256 over the exact raw body. v2: "Finatic-Signature-Timestamp" (Unix
// seconds of the send attempt) and "Finatic-Signature-V2: v2=<hex>", HMAC-SHA256
// over "<timestamp>.<raw body>", so the replay window is measured on the signed
// send time. Every header is mirrored as X-Finatic-*. During a secret rotation
// the sender may list one signature per active secret, comma-separated.
// Finatic-Timestamp (the event time) is unsigned and never used for freshness.
// Deliveries are at-least-once: deduplicate on eventId.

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

// WebhookSignatureTimestampHeaders carry the signed send time (v2).
var WebhookSignatureTimestampHeaders = []string{"Finatic-Signature-Timestamp", "X-Finatic-Signature-Timestamp"}

// WebhookSignatureV2Headers carry the v2 signature(s).
var WebhookSignatureV2Headers = []string{"Finatic-Signature-V2", "X-Finatic-Signature-V2"}

var (
	hexSHA256   = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	unixSeconds = regexp.MustCompile(`^[0-9]{1,12}$`)
)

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

// WithTolerance sets the replay window on the signed send time (default 300s).
// 0 skips the window, for example when processing a manual redelivery;
// deduplicate on eventId either way.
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
// When the v2 headers are present the signature is checked over
// "<Finatic-Signature-Timestamp>.<body>" and the replay window is measured on
// that signed send time (never on the body's createdAt, so late deliveries after
// an outage still verify). A delivery with only the v1 header is verified
// without a freshness check; deduplicate on eventId. Use VerifyWebhookSecrets
// to accept several secrets during a rotation.
//
//	body, _ := io.ReadAll(r.Body)
//	event, err := finatic.VerifyWebhook(body, r.Header, os.Getenv("FINATIC_WEBHOOK_SECRET"))
//	var verr *finatic.WebhookVerificationError
//	if errors.As(err, &verr) { http.Error(w, verr.Reason, http.StatusBadRequest); return }
func VerifyWebhook(rawBody []byte, header http.Header, secret string, opts ...VerifyOption) (*WebhookEvent, error) {
	if secret == "" {
		return nil, errors.New("finatic webhook: the endpoint signing secret is required")
	}
	return VerifyWebhookSecrets(rawBody, header, []string{secret}, opts...)
}

// VerifyWebhookSecrets is VerifyWebhook for a secret rotation: the delivery is
// authentic if any listed secret matches any signature the sender attached.
func VerifyWebhookSecrets(rawBody []byte, header http.Header, secrets []string, opts ...VerifyOption) (*WebhookEvent, error) {
	o := verifyOptions{tolerance: DefaultWebhookTolerance, now: time.Now}
	for _, opt := range opts {
		opt(&o)
	}
	var active []string
	for _, s := range secrets {
		if s != "" {
			active = append(active, s)
		}
	}
	if len(active) == 0 {
		return nil, errors.New("finatic webhook: the endpoint signing secret is required")
	}
	tsText := firstHeader(header, WebhookSignatureTimestampHeaders)
	v2Text := firstHeader(header, WebhookSignatureV2Headers)
	v1Text := firstHeader(header, WebhookSignatureHeaders)

	switch {
	case tsText != "" && v2Text != "":
		if !unixSeconds.MatchString(tsText) {
			return nil, verifyErr(ReasonInvalidSignatureFormat, "Finatic-Signature-Timestamp must be Unix seconds")
		}
		sigs, ok := parseSignatureList(v2Text, "v2=")
		if !ok {
			return nil, verifyErr(ReasonInvalidSignatureFormat, "Finatic-Signature-V2 must be v2=<64 hex>[,v2=<64 hex>...]")
		}
		signed := append([]byte(tsText+"."), rawBody...)
		if !anySignatureMatches(signed, sigs, active) {
			return nil, verifyErr(ReasonSignatureMismatch, "webhook signature does not match")
		}
		if o.tolerance > 0 {
			sent, _ := strconv.ParseInt(tsText, 10, 64)
			skew := math.Abs(float64(o.now().Unix() - sent))
			if skew > o.tolerance.Seconds() {
				return nil, verifyErr(ReasonTimestampOutsideTolerance,
					"webhook send time is %.0fs from now (tolerance %.0fs)", skew, o.tolerance.Seconds())
			}
		}
	case tsText != "" || v2Text != "":
		return nil, verifyErr(ReasonInvalidSignatureFormat, "Finatic-Signature-Timestamp and Finatic-Signature-V2 must be sent together")
	case v1Text != "":
		sigs, ok := parseSignatureList(v1Text, "sha256=")
		if !ok {
			return nil, verifyErr(ReasonInvalidSignatureFormat, "Finatic-Signature must be sha256=<hex>")
		}
		if !anySignatureMatches(rawBody, sigs, active) {
			return nil, verifyErr(ReasonSignatureMismatch, "webhook signature does not match")
		}
	default:
		return nil, verifyErr(ReasonMissingSignature, "Finatic-Signature header is missing")
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &fields); err != nil || fields == nil {
		return nil, verifyErr(ReasonInvalidPayload, "webhook body must be a JSON object")
	}
	event := &WebhookEvent{Raw: append([]byte(nil), rawBody...)}
	if err := json.Unmarshal(rawBody, &event.FDXWebhookPayload); err != nil {
		return nil, verifyErr(ReasonInvalidPayload, "signature is valid but the body does not match FDXWebhookPayload: %v", err)
	}
	return event, nil
}

func firstHeader(header http.Header, names []string) string {
	for _, name := range names {
		if v := strings.TrimSpace(headerValue(header, name)); v != "" {
			return v
		}
	}
	return ""
}

// parseSignatureList parses "<prefix><64 hex>[,<prefix><64 hex>...]".
func parseSignatureList(text, prefix string) ([][]byte, bool) {
	var out [][]byte
	for _, part := range strings.Split(text, ",") {
		hexSig, ok := strings.CutPrefix(strings.TrimSpace(part), prefix)
		if !ok || !hexSHA256.MatchString(hexSig) {
			return nil, false
		}
		raw, err := hex.DecodeString(hexSig)
		if err != nil {
			return nil, false
		}
		out = append(out, raw)
	}
	return out, len(out) > 0
}

// anySignatureMatches compares every secret against every signature (no early
// exit) in constant time per comparison.
func anySignatureMatches(signed []byte, sigs [][]byte, secrets []string) bool {
	matched := false
	for _, secret := range secrets {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(signed)
		want := mac.Sum(nil)
		for _, got := range sigs {
			if hmac.Equal(got, want) {
				matched = true
			}
		}
	}
	return matched
}
