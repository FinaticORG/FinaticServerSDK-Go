// Hand-written (not generated).

package finatic

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Retry policy shared by every Finatic SDK.
const (
	// DefaultMaxRetries is the number of retries after the first attempt.
	DefaultMaxRetries = 3
	// RetryBaseDelay is the first backoff ceiling; it doubles per attempt.
	RetryBaseDelay = 500 * time.Millisecond
	// RetryMaxBackoff caps the exponential backoff ceiling.
	RetryMaxBackoff = 8 * time.Second
	// RetryAfterMax is the longest Retry-After the SDK waits for. A longer
	// value ends retrying and the response is returned as is.
	RetryAfterMax = 60 * time.Second
)

var retryableStatuses = map[int]bool{429: true, 502: true, 503: true, 504: true}

// IsRetryableRequest reports whether a request may be sent again without
// risking a duplicate effect: GET/HEAD/OPTIONS always, POST/PUT/PATCH/DELETE
// only when they carry a non-empty Idempotency-Key header.
func IsRetryableRequest(method string, header http.Header) bool {
	switch strings.ToUpper(method) {
	case "", http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return strings.TrimSpace(headerValue(header, "Idempotency-Key")) != ""
	}
	return false
}

// retryAfterSeconds is delta-seconds: digits with an optional fraction. It
// rejects NaN, Inf, exponents and signs that strconv.ParseFloat accepts.
var retryAfterSeconds = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// ParseRetryAfter returns the wait a Retry-After value asks for (delta-seconds
// or HTTP-date). ok is false when the value is missing or unparseable.
func ParseRetryAfter(value string, now time.Time) (wait time.Duration, ok bool) {
	text := strings.TrimSpace(value)
	if text == "" {
		return 0, false
	}
	if retryAfterSeconds.MatchString(text) {
		seconds, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return 0, false
		}
		// Cap before converting: a huge value overflows time.Duration. Anything
		// over RetryAfterMax ends retrying anyway.
		if limit := float64(RetryAfterMax/time.Second) + 1; seconds > limit {
			seconds = limit
		}
		return time.Duration(seconds * float64(time.Second)), true
	}
	when, err := http.ParseTime(text)
	if err != nil {
		return 0, false
	}
	if d := when.Sub(now); d > 0 {
		return d, true
	}
	return 0, true
}

// BackoffDelay is full-jitter exponential backoff for retry number attempt
// (0-based): a uniform value in [0, min(8s, 0.5s * 2^attempt)).
func BackoffDelay(attempt int, random func() float64) time.Duration {
	ceiling := RetryMaxBackoff
	if attempt < 5 {
		if c := RetryBaseDelay << attempt; c < ceiling {
			ceiling = c
		}
	}
	return time.Duration(random() * float64(ceiling))
}

// Transport is an http.RoundTripper that adds the X-Finatic-SDK header to every
// request and retries idempotent requests on 429/502/503/504 and connection
// errors. Writes without an Idempotency-Key are never retried.
type Transport struct {
	// Base performs the requests; http.DefaultTransport when nil.
	Base http.RoundTripper
	// MaxRetries is the number of retries after the first attempt (0 disables).
	MaxRetries int

	sleep  func(context.Context, time.Duration) error
	random func() float64
	now    func() time.Time
}

// NewTransport wraps base (http.DefaultTransport when nil).
func NewTransport(base http.RoundTripper, maxRetries int) *Transport {
	if maxRetries < 0 {
		maxRetries = 0
	}
	return &Transport{Base: base, MaxRetries: maxRetries}
}

func (t *Transport) base() http.RoundTripper {
	if t.Base != nil {
		return t.Base
	}
	return http.DefaultTransport
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	sleep, random, now := t.sleep, t.random, t.now
	if sleep == nil {
		sleep = sleepContext
	}
	if random == nil {
		random = rand.Float64
	}
	if now == nil {
		now = time.Now
	}

	out := req.Clone(req.Context())
	out.Header.Set(SDKHeaderName, SDKHeaderValue)
	retryable := t.MaxRetries > 0 && IsRetryableRequest(req.Method, req.Header) &&
		(req.Body == nil || req.Body == http.NoBody || req.GetBody != nil)

	for attempt := 0; ; attempt++ {
		if attempt > 0 && out.GetBody != nil {
			body, err := out.GetBody()
			if err != nil {
				return nil, err
			}
			out.Body = body
		}
		resp, err := t.base().RoundTrip(out)

		var delay time.Duration
		retry := false
		if retryable && attempt < t.MaxRetries && req.Context().Err() == nil {
			switch {
			case err == nil && retryableStatuses[resp.StatusCode]:
				if wait, ok := ParseRetryAfter(resp.Header.Get("Retry-After"), now()); ok {
					retry, delay = wait <= RetryAfterMax, wait
				} else {
					retry, delay = true, BackoffDelay(attempt, random)
				}
			case err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded):
				// No response at all: connection refused/reset, DNS, timeout.
				retry, delay = true, BackoffDelay(attempt, random)
			}
		}
		if !retry {
			return resp, err
		}
		if resp != nil {
			resp.Body.Close()
		}
		if serr := sleep(req.Context(), delay); serr != nil {
			return nil, serr
		}
	}
}

func headerValue(header http.Header, name string) string {
	if v := header.Get(name); v != "" {
		return v
	}
	for key, values := range header {
		if strings.EqualFold(key, name) && len(values) > 0 {
			return values[0]
		}
	}
	return ""
}
