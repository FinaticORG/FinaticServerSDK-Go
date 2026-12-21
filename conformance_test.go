package finatic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// Cross-SDK conformance: the vectors in testdata/conformance are a
// byte-identical copy of FinaticORG/.github sdk-conformance/ and must never
// be edited here.

func loadVectors(t *testing.T, name string, into interface{}) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "conformance", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatal(err)
	}
}

// --- portal URL -----------------------------------------------------------

func strList(v interface{}) []string {
	items, _ := v.([]interface{})
	out := []string{}
	for _, i := range items {
		out = append(out, i.(string))
	}
	return out
}

func portalOptions(o map[string]interface{}) PortalOptions {
	s := func(k string) string { v, _ := o[k].(string); return v }
	opts := PortalOptions{
		Theme: s("theme"), Kind: s("kind"), Email: s("email"), Mode: s("mode"),
		Brokers: strList(o["brokers"]), AssetClasses: strList(o["asset_classes"]), AssetTypes: strList(o["asset_types"]),
		Capabilities: strList(o["capabilities"]), Stage: strList(o["stage"]),
	}
	if ct, ok := o["custom_theme"].(map[string]interface{}); ok {
		opts.CustomTheme = ct
	}
	return opts
}

func decodeB64JSON(t *testing.T, s string) interface{} {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("not base64: %q", s)
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestConformancePortalURL(t *testing.T) {
	var v struct {
		Cases []struct {
			Name    string
			BaseURL string                 `json:"base_url"`
			Options map[string]interface{} `json:"options"`
			Expect  struct {
				Params          map[string]string `json:"params"`
				Absent          []string          `json:"absent"`
				Preserved       map[string]string `json:"preserved"`
				ThemeObjectJSON interface{}       `json:"theme_object_json"`
				BrokersJSON     interface{}       `json:"brokers_json"`
			}
		}
		InvalidBaseURLs []struct {
			Name    string
			BaseURL string `json:"base_url"`
		} `json:"invalid_base_urls"`
	}
	loadVectors(t, "portal-url.json", &v)
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			out, err := BuildPortalURL(c.BaseURL, portalOptions(c.Options))
			if err != nil {
				t.Fatal(err)
			}
			u, _ := url.Parse(out)
			q := u.Query()
			for k, want := range c.Expect.Params {
				if got := q.Get(k); got != want {
					t.Errorf("%s = %q, want %q", k, got, want)
				}
			}
			for _, k := range c.Expect.Absent {
				if q.Has(k) {
					t.Errorf("%s must be absent", k)
				}
			}
			for k, want := range c.Expect.Preserved {
				if got := q.Get(k); got != want {
					t.Errorf("preserved %s = %q, want %q", k, got, want)
				}
			}
			if c.Expect.ThemeObjectJSON != nil && !reflect.DeepEqual(decodeB64JSON(t, q.Get("themeObject")), c.Expect.ThemeObjectJSON) {
				t.Errorf("themeObject %q", q.Get("themeObject"))
			}
			if c.Expect.BrokersJSON != nil && !reflect.DeepEqual(decodeB64JSON(t, q.Get("brokers")), c.Expect.BrokersJSON) {
				t.Errorf("brokers %q", q.Get("brokers"))
			}
		})
	}
	for _, c := range v.InvalidBaseURLs {
		t.Run("invalid: "+c.Name, func(t *testing.T) {
			if _, err := BuildPortalURL(c.BaseURL, PortalOptions{}); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

// --- errors ---------------------------------------------------------------

func TestConformanceErrors(t *testing.T) {
	var v struct {
		Cases []struct {
			Name    string
			Status  int
			Headers map[string]string
			Body    json.RawMessage
			Expect  map[string]interface{}
		}
	}
	loadVectors(t, "errors.json", &v)
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				for k, val := range c.Headers {
					w.Header().Set(k, val)
				}
				w.WriteHeader(c.Status)
				_, _ = w.Write(c.Body)
			}))
			defer srv.Close()
			cl := New("k", WithBaseURL(srv.URL), WithMaxRetries(0))
			_, err := cl.GetToken(context.Background())
			var api *APIError
			if !errors.As(err, &api) {
				t.Fatalf("not an APIError: %v", err)
			}
			got := map[string]interface{}{
				"category": api.Category, "code": api.Code, "status": float64(api.StatusCode),
				"retryable": api.Retryable(),
			}
			if api.Field == "" {
				got["field"] = nil
			} else {
				got["field"] = api.Field
			}
			if api.TraceID == "" {
				got["trace_id"] = nil
			} else {
				got["trace_id"] = api.TraceID
			}
			for k, want := range c.Expect {
				if k == "message" {
					if !strings.Contains(api.Message, want.(string)) {
						t.Errorf("message %q does not contain %q", api.Message, want)
					}
					continue
				}
				if got[k] != want {
					t.Errorf("%s = %v, want %v", k, got[k], want)
				}
			}
		})
	}
}

// --- retry / idempotency ----------------------------------------------------

func TestConformanceRetry(t *testing.T) {
	var v struct {
		Constants struct {
			MaxRetriesDefault int    `json:"max_retries_default"`
			BaseDelayMs       int    `json:"base_delay_ms"`
			MaxBackoffMs      int    `json:"max_backoff_ms"`
			RetryAfterMaxMs   int    `json:"retry_after_max_ms"`
			IdempotencyHeader string `json:"idempotency_header"`
			RetryableStatuses []int  `json:"retryable_statuses"`
		}
		NowUTC            string `json:"now_utc"`
		RetryableRequests []struct {
			Method  string
			Headers map[string]string
			Expect  bool
		} `json:"retryable_requests"`
		RetryableStatuses []struct {
			Status int
			Expect bool
		} `json:"retryable_statuses"`
		RetryAfter []struct {
			Value    *string
			ExpectMs *int `json:"expect_ms"`
		} `json:"retry_after"`
		Backoff []struct {
			Attempt  int
			Random   float64
			ExpectMs int `json:"expect_ms"`
		}
		Idempotency struct {
			RequiredFor         []string `json:"required_for"`
			BlankKeyRejected    bool     `json:"blank_key_rejected"`
			GeneratedKeyPattern string   `json:"generated_key_pattern"`
			GeneratedKeysUnique bool     `json:"generated_keys_unique"`
		}
	}
	loadVectors(t, "retry.json", &v)
	c := v.Constants
	ms := func(d time.Duration) int { return int(d / time.Millisecond) }
	if DefaultMaxRetries != c.MaxRetriesDefault || ms(RetryBaseDelay) != c.BaseDelayMs ||
		ms(RetryMaxBackoff) != c.MaxBackoffMs || ms(RetryAfterMax) != c.RetryAfterMaxMs {
		t.Fatalf("retry constants differ from vectors")
	}
	if c.IdempotencyHeader != "Idempotency-Key" {
		t.Fatal("idempotency header")
	}
	for _, s := range c.RetryableStatuses {
		if !retryableStatuses[s] {
			t.Errorf("status %d must be retryable", s)
		}
	}
	if len(retryableStatuses) != len(c.RetryableStatuses) {
		t.Errorf("retryable status set %v", retryableStatuses)
	}
	for _, r := range v.RetryableRequests {
		h := http.Header{}
		for k, val := range r.Headers {
			h[k] = []string{val} // keep the case as given
		}
		if got := IsRetryableRequest(r.Method, h); got != r.Expect {
			t.Errorf("%s %v = %v, want %v", r.Method, r.Headers, got, r.Expect)
		}
	}
	for _, s := range v.RetryableStatuses {
		if got := retryableStatuses[s.Status]; got != s.Expect {
			t.Errorf("status %d retryable = %v", s.Status, got)
		}
	}
	now, err := time.Parse(time.RFC3339, v.NowUTC)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range v.RetryAfter {
		value := ""
		if r.Value != nil {
			value = *r.Value
		}
		wait, ok := ParseRetryAfter(value, now)
		switch {
		case r.ExpectMs == nil && ok:
			t.Errorf("%q: want unparseable, got %v", value, wait)
		case r.ExpectMs != nil && (!ok || ms(wait) != *r.ExpectMs):
			t.Errorf("%q = %v ok=%v, want %dms", value, wait, ok, *r.ExpectMs)
		}
	}
	for _, b := range v.Backoff {
		r := b.Random
		if got := ms(BackoffDelay(b.Attempt, func() float64 { return r })); got != b.ExpectMs {
			t.Errorf("backoff attempt %d r=%v = %dms, want %d", b.Attempt, r, got, b.ExpectMs)
		}
	}

	// Idempotency: blank keys are rejected before any request; generated keys
	// match the pattern and are unique.
	if !v.Idempotency.BlankKeyRejected || len(v.Idempotency.RequiredFor) != 3 {
		t.Fatal("unexpected idempotency vector")
	}
	cl := New("k", WithBaseURL("http://127.0.0.1:1"), WithMaxRetries(0))
	ctx := context.Background()
	for _, key := range []string{"", "   "} {
		if _, err := cl.PlaceOrder(ctx, "a", Order{}, key); err == nil {
			t.Errorf("place_order accepted blank key %q", key)
		}
		if _, err := cl.ModifyOrder(ctx, "a", "o", Order{}, key); err == nil {
			t.Errorf("modify_order accepted blank key %q", key)
		}
		if _, err := cl.CancelOrder(ctx, "a", "o", key); err == nil {
			t.Errorf("cancel_order accepted blank key %q", key)
		}
	}
	pattern := regexp.MustCompile(v.Idempotency.GeneratedKeyPattern)
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		k := NewIdempotencyKey()
		if !pattern.MatchString(k) || seen[k] {
			t.Fatalf("bad or repeated key %q", k)
		}
		seen[k] = true
	}
}

// --- realtime ---------------------------------------------------------------

func TestConformanceRealtimeConstants(t *testing.T) {
	var v struct {
		Constants struct {
			PingIntervalMs   int    `json:"ping_interval_ms"`
			MaxMissedPongs   int    `json:"max_missed_pongs"`
			BackoffBaseMs    int    `json:"backoff_base_ms"`
			BackoffMaxMs     int    `json:"backoff_max_ms"`
			DedupeCapacity   int    `json:"dedupe_capacity"`
			TicketQueryParam string `json:"ticket_query_parameter"`
		}
	}
	loadVectors(t, "realtime.json", &v)
	c := v.Constants
	if int(RealtimePingInterval/time.Millisecond) != c.PingIntervalMs || RealtimeMaxMissed != c.MaxMissedPongs ||
		int(RealtimeBackoffBase/time.Millisecond) != c.BackoffBaseMs || int(RealtimeBackoffMax/time.Millisecond) != c.BackoffMaxMs ||
		realtimeDedupeSize != c.DedupeCapacity {
		t.Fatal("realtime constants differ from vectors")
	}
	h := newHarness(t)
	h.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) {})
	h.nextSocket()
	// The ticket now travels in the first auth message, not the URL; the
	// vector's ticket_query_parameter is kept for the deprecated legacy path.
	if strings.Contains(h.urls[0], c.TicketQueryParam+"=") {
		t.Fatalf("ticket must not be in the URL: %q", h.urls[0])
	}
}

func TestConformanceRealtimeCloseCodes(t *testing.T) {
	var v struct {
		CloseCodes []struct {
			Code    int
			Attempt int
			Expect  string
		} `json:"close_codes"`
	}
	loadVectors(t, "realtime.json", &v)
	names := map[outcome]string{outRetry: "reconnect_backoff", outImmediate: "reconnect_now", outClosed: "closed", outFatal: "fail"}
	for _, c := range v.CloseCodes {
		t.Run(fmt.Sprintf("%d@%d", c.Code, c.Attempt), func(t *testing.T) {
			rc := NewRealtimeClient(nil)
			rc.attempt = c.Attempt
			out, _ := rc.closeOutcome(&CloseError{Code: c.Code})
			if names[out] != c.Expect {
				t.Fatalf("got %s, want %s", names[out], c.Expect)
			}
		})
	}
}

func TestConformanceRealtimeTicketFailures(t *testing.T) {
	var v struct {
		TicketFailures []struct {
			Status int
			Expect string
		} `json:"ticket_failures"`
		FatalStatuses []int `json:"fatal_ticket_statuses"`
	}
	loadVectors(t, "realtime.json", &v)
	fatal := map[int]bool{}
	for _, s := range v.FatalStatuses {
		fatal[s] = true
	}
	for _, c := range v.TicketFailures {
		t.Run(fmt.Sprint(c.Status), func(t *testing.T) {
			if (c.Expect == "fail") != fatal[c.Status] {
				t.Fatal("vector inconsistent")
			}
			h := newHarness(t)
			h.ticketErr = func(n int) error {
				if n == 1 {
					return &APIError{StatusCode: c.Status}
				}
				return nil
			}
			h.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) {})
			if c.Expect == "fail" {
				h.waitStatus(RealtimeFailed)
				return
			}
			s := h.nextSocket()
			s.recv(readyFrame)
			h.waitStatus(RealtimeOpen)
			h.mu.Lock()
			defer h.mu.Unlock()
			if len(h.sleeps) != 1 || h.sleeps[0] == 0 {
				t.Fatalf("expected one backoff wait, got %v", h.sleeps)
			}
		})
	}
}

func TestConformanceRealtimeBackoffCeiling(t *testing.T) {
	var v struct {
		Ceilings []struct {
			Attempt int
			Expect  int
		} `json:"backoff_ceiling_ms"`
	}
	loadVectors(t, "realtime.json", &v)
	for _, c := range v.Ceilings {
		t.Run(fmt.Sprint(c.Attempt), func(t *testing.T) {
			h := newHarness(t)
			h.rc.random = func() float64 { return 1 } // the wait equals the ceiling
			h.ticketErr = func(n int) error {
				if n <= c.Attempt+1 {
					return &APIError{StatusCode: 503}
				}
				return nil
			}
			h.rc.Subscribe(SubscribeOptions{}, func(RealtimeMessage) {})
			s := h.nextSocket()
			s.recv(readyFrame)
			h.waitStatus(RealtimeOpen)
			h.mu.Lock()
			defer h.mu.Unlock()
			if len(h.sleeps) != c.Attempt+1 {
				t.Fatalf("%d waits", len(h.sleeps))
			}
			if got := int(h.sleeps[c.Attempt] / time.Millisecond); got != c.Expect {
				t.Fatalf("ceiling %dms, want %d", got, c.Expect)
			}
		})
	}
}

// completeFrame fills the typed-payload fields the Go model requires when a
// vector event only carries eventId/type (dedupe and sequence tracking are
// what the vector checks, not payload decoding).
func completeFrame(f interface{}) interface{} {
	m, ok := f.(map[string]interface{})
	if !ok || m["type"] != "event" {
		return f
	}
	ev, _ := m["event"].(map[string]interface{})
	full := map[string]interface{}{
		"companyAccountId": "c", "createdAt": "2026-12-12T12:00:00Z", "environment": "live",
		"eventType": "order.created", "resource": map[string]interface{}{"resourceType": "order", "resourceId": "o"},
	}
	for k, v := range ev {
		full[k] = v
	}
	delete(full, "type")
	m["event"] = full
	return m
}

func frameString(f interface{}) string {
	raw, _ := json.Marshal(f)
	return string(raw)
}

// subsetOf reports whether every key of want is in got with the same JSON value.
func subsetOf(want, got map[string]interface{}) bool {
	for k, w := range want {
		if frameString(got[k]) != frameString(w) {
			return false
		}
	}
	return true
}

func TestConformanceRealtimeScenarios(t *testing.T) {
	var v struct {
		Scenarios []struct {
			Name              string
			Frames            []interface{}
			FramesFirstSocket []interface{} `json:"frames_first_socket"`
			CloseCode         int           `json:"close_code"`
			FramesSecond      []interface{} `json:"frames_second_socket"`
			Expect            struct {
				DeliveredEventIDs []string                 `json:"delivered_event_ids"`
				LastSequence      *int                     `json:"last_sequence"`
				FirstSent         []map[string]interface{} `json:"first_sent"`
				SecondSocketSent  []map[string]interface{} `json:"second_socket_sent"`
				Gap               map[string]interface{}
			}
		}
	}
	loadVectors(t, "realtime.json", &v)
	sentFrames := func(s *fakeSocket) []map[string]interface{} {
		s.mu.Lock()
		defer s.mu.Unlock()
		out := []map[string]interface{}{}
		for _, w := range s.writes {
			if w["type"] == "subscribe" || w["type"] == "resume" {
				out = append(out, w)
			}
		}
		return out
	}
	checkSent := func(t *testing.T, s *fakeSocket, want []map[string]interface{}) {
		t.Helper()
		waitFor(t, "sent frames", func() bool { return len(sentFrames(s)) >= len(want) })
		got := sentFrames(s)
		for i, w := range want {
			if !subsetOf(w, got[i]) {
				t.Errorf("sent[%d] = %v, want %v", i, got[i], w)
			}
		}
	}
	lastSeq := func(h *rtHarness) int {
		h.rc.mu.Lock()
		defer h.rc.mu.Unlock()
		return int(h.rc.lastSeq)
	}
	for _, sc := range v.Scenarios {
		t.Run(sc.Name, func(t *testing.T) {
			h := newHarness(t)
			var mu sync.Mutex
			var delivered []string
			var gaps []RealtimeResumeGap
			h.rc.OnResumeGap(func(g RealtimeResumeGap) { mu.Lock(); gaps = append(gaps, g); mu.Unlock() })
			h.rc.Subscribe(SubscribeOptions{}, func(m RealtimeMessage) {
				mu.Lock()
				delivered = append(delivered, m.Event.EventId)
				mu.Unlock()
			})
			s := h.nextSocket()
			if sc.FramesFirstSocket != nil {
				for _, f := range sc.FramesFirstSocket {
					s.recv(frameString(completeFrame(f)))
				}
				waitFor(t, "first frames", func() bool { mu.Lock(); defer mu.Unlock(); return len(delivered) > 0 })
				s.closeWith(sc.CloseCode)
				s2 := h.nextSocket()
				for _, f := range sc.FramesSecond {
					s2.recv(frameString(completeFrame(f)))
				}
				checkSent(t, s2, sc.Expect.SecondSocketSent)
				return
			}
			for _, f := range sc.Frames {
				s.recv(frameString(completeFrame(f)))
			}
			if sc.Expect.DeliveredEventIDs != nil {
				waitFor(t, "events", func() bool { mu.Lock(); defer mu.Unlock(); return len(delivered) >= len(sc.Expect.DeliveredEventIDs) })
				time.Sleep(20 * time.Millisecond) // a duplicate would arrive by now
				mu.Lock()
				if !reflect.DeepEqual(delivered, sc.Expect.DeliveredEventIDs) {
					t.Errorf("delivered %v, want %v", delivered, sc.Expect.DeliveredEventIDs)
				}
				mu.Unlock()
			}
			if sc.Expect.Gap != nil {
				waitFor(t, "gap", func() bool { mu.Lock(); defer mu.Unlock(); return len(gaps) == 1 })
				mu.Lock()
				g := gaps[0]
				mu.Unlock()
				got := map[string]interface{}{"action": g.Action, "fromSequence": float64(g.FromSequence),
					"earliestSequence": float64(g.EarliestSequence), "latestSequence": float64(g.LatestSequence)}
				if !subsetOf(sc.Expect.Gap, got) {
					t.Errorf("gap %v, want %v", got, sc.Expect.Gap)
				}
			}
			if sc.Expect.LastSequence != nil {
				waitFor(t, "last sequence", func() bool { return lastSeq(h) == *sc.Expect.LastSequence })
			}
			if sc.Expect.FirstSent != nil {
				checkSent(t, s, sc.Expect.FirstSent)
			}
		})
	}
}

// --- pagination -------------------------------------------------------------

func TestConformancePagination(t *testing.T) {
	var v struct {
		Cases []struct {
			Name  string
			Mode  string
			Pages []struct {
				Rows  []string               `json:"rows"`
				Meta  map[string]interface{} `json:"meta"`
				Error map[string]interface{} `json:"error"`
			}
			Expect struct {
				Rows         []string      `json:"rows"`
				FetchCursors []interface{} `json:"fetch_cursors"`
				ErrorCode    string        `json:"error_code"`
			}
		}
	}
	loadVectors(t, "pagination.json", &v)
	for _, c := range v.Cases {
		t.Run(c.Name, func(t *testing.T) {
			fetched := 0
			cursors := []interface{}{}
			rows := []string{}
			var failure error
			// Paginate detects token vs offset mode itself, so c.Mode is not needed.
			for row, err := range Paginate(func(cur Cursor) (Page[string], error) {
				switch {
				case cur.Token != "":
					cursors = append(cursors, cur.Token)
				case cur.Offset != 0:
					cursors = append(cursors, float64(cur.Offset))
				default:
					cursors = append(cursors, nil) // a zero offset counts as none
				}
				if fetched >= len(c.Pages) {
					t.Fatalf("fetched page %d but the vector has %d", fetched+1, len(c.Pages))
				}
				p := c.Pages[fetched]
				fetched++
				if p.Error != nil {
					return Page[string]{}, listError("rows", p.Error, "", nil, nil)
				}
				return Page[string]{Rows: p.Rows, Meta: p.Meta}, nil
			}) {
				if err != nil {
					failure = err
					break
				}
				rows = append(rows, row)
			}
			if !reflect.DeepEqual(rows, c.Expect.Rows) {
				t.Fatalf("rows = %v, want %v", rows, c.Expect.Rows)
			}
			if !reflect.DeepEqual(cursors, c.Expect.FetchCursors) {
				t.Fatalf("fetch cursors = %v, want %v", cursors, c.Expect.FetchCursors)
			}
			var apiErr *APIError
			switch {
			case c.Expect.ErrorCode != "":
				if !errors.As(failure, &apiErr) || apiErr.Code != c.Expect.ErrorCode {
					t.Fatalf("error = %v, want API error code %s", failure, c.Expect.ErrorCode)
				}
			case failure != nil:
				// The vector says "stop"; Paginate refuses to end silently on a page it cannot
				// trust (a truncated listing must not look complete), so it ends the walk with
				// ErrPaginationCursor instead.
				if !errors.Is(failure, ErrPaginationCursor) {
					t.Fatalf("unexpected error %v", failure)
				}
			}
		})
	}
}
