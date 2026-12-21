package finatic

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testTransport(maxRetries int, slept *[]time.Duration) *Transport {
	t := NewTransport(nil, maxRetries)
	t.sleep = func(_ context.Context, d time.Duration) error { *slept = append(*slept, d); return nil }
	t.random = func() float64 { return 0.5 }
	return t
}

func statusServer(t *testing.T, statuses []int, header http.Header) (*httptest.Server, *int32, *[]string) {
	t.Helper()
	var calls int32
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if r.Header.Get(SDKHeaderName) != SDKHeaderValue {
			w.WriteHeader(400)
			return
		}
		for k, v := range header {
			w.Header()[k] = v
		}
		status := 200
		if int(n) <= len(statuses) {
			status = statuses[n-1]
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls, &bodies
}

func do(t *testing.T, tr *Transport, method, url, body string, header http.Header) *http.Response {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, url, rd)
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestRetriesGetOnRetryableStatuses(t *testing.T) {
	for _, status := range []int{429, 502, 503, 504} {
		var slept []time.Duration
		srv, calls, _ := statusServer(t, []int{status, status}, nil)
		resp := do(t, testTransport(3, &slept), "GET", srv.URL, "", nil)
		if resp.StatusCode != 200 || *calls != 3 || len(slept) != 2 {
			t.Fatalf("status %d: got %d after %d calls, %d sleeps", status, resp.StatusCode, *calls, len(slept))
		}
		// full jitter with random()=0.5: 0.25s then 0.5s
		if slept[0] != 250*time.Millisecond || slept[1] != 500*time.Millisecond {
			t.Fatalf("backoff = %v", slept)
		}
	}
}

func TestDoesNotRetryOtherStatuses(t *testing.T) {
	var slept []time.Duration
	srv, calls, _ := statusServer(t, []int{500}, nil)
	if resp := do(t, testTransport(3, &slept), "GET", srv.URL, "", nil); resp.StatusCode != 500 || *calls != 1 {
		t.Fatalf("500 retried: %d calls", *calls)
	}
}

func TestWritesRetriedOnlyWithIdempotencyKey(t *testing.T) {
	var slept []time.Duration
	srv, calls, _ := statusServer(t, []int{503}, nil)
	if resp := do(t, testTransport(3, &slept), "POST", srv.URL, `{"a":1}`, nil); resp.StatusCode != 503 || *calls != 1 {
		t.Fatalf("unkeyed POST retried: %d calls", *calls)
	}
	srv2, calls2, bodies := statusServer(t, []int{503}, nil)
	resp := do(t, testTransport(3, &slept), "POST", srv2.URL, `{"a":1}`, http.Header{"Idempotency-Key": {"k1"}})
	if resp.StatusCode != 200 || *calls2 != 2 {
		t.Fatalf("keyed POST: %d after %d calls", resp.StatusCode, *calls2)
	}
	if (*bodies)[1] != `{"a":1}` {
		t.Fatalf("body not replayed on retry: %q", (*bodies)[1])
	}
	srv3, calls3, _ := statusServer(t, []int{503}, nil)
	do(t, testTransport(3, &slept), "DELETE", srv3.URL, "", http.Header{"Idempotency-Key": {"  "}})
	if *calls3 != 1 {
		t.Fatal("blank Idempotency-Key must not enable retries")
	}
}

func TestHonorsRetryAfter(t *testing.T) {
	var slept []time.Duration
	srv, calls, _ := statusServer(t, []int{429}, http.Header{"Retry-After": {"2"}})
	do(t, testTransport(3, &slept), "GET", srv.URL, "", nil)
	if *calls != 2 || slept[0] != 2*time.Second {
		t.Fatalf("Retry-After ignored: calls %d slept %v", *calls, slept)
	}
	slept = nil
	srv2, calls2, _ := statusServer(t, []int{429}, http.Header{"Retry-After": {"61"}})
	if resp := do(t, testTransport(3, &slept), "GET", srv2.URL, "", nil); resp.StatusCode != 429 || *calls2 != 1 {
		t.Fatalf("Retry-After over 60s should return the response: calls %d", *calls2)
	}
}

func TestParseRetryAfterHTTPDate(t *testing.T) {
	now := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	wait, ok := ParseRetryAfter(now.Add(5*time.Second).Format(http.TimeFormat), now)
	if !ok || wait != 5*time.Second {
		t.Fatalf("http-date: %v %v", wait, ok)
	}
	if _, ok := ParseRetryAfter("soon", now); ok {
		t.Fatal("garbage parsed")
	}
}

func TestParseRetryAfterRejectsHostileValues(t *testing.T) {
	now := time.Date(2026, 12, 12, 15, 0, 0, 0, time.UTC)
	for _, v := range []string{"NaN", "Inf", "+Inf", "-1", "1e3", "0x10", "+5"} {
		if wait, ok := ParseRetryAfter(v, now); ok {
			t.Errorf("%q parsed as %v", v, wait)
		}
	}
	// A huge value is capped (no Duration overflow) and still ends retrying.
	wait, ok := ParseRetryAfter("100000000000000000000000000000", now)
	if !ok || wait <= RetryAfterMax {
		t.Fatalf("huge: %v %v", wait, ok)
	}
}

func TestMaxRetriesAndDisable(t *testing.T) {
	var slept []time.Duration
	srv, calls, _ := statusServer(t, []int{503, 503, 503, 503, 503}, nil)
	if resp := do(t, testTransport(3, &slept), "GET", srv.URL, "", nil); resp.StatusCode != 503 || *calls != 4 {
		t.Fatalf("want 1+3 attempts, got %d", *calls)
	}
	srv2, calls2, _ := statusServer(t, []int{503}, nil)
	do(t, testTransport(0, &slept), "GET", srv2.URL, "", nil)
	if *calls2 != 1 {
		t.Fatal("MaxRetries 0 must disable retries")
	}
}

func TestRetriesConnectionErrors(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // connection refused
	var slept []time.Duration
	req, _ := http.NewRequest("GET", "http://"+addr, nil)
	_, err = (&http.Client{Transport: testTransport(2, &slept)}).Do(req)
	if err == nil || len(slept) != 2 {
		t.Fatalf("connection errors: err %v sleeps %d", err, len(slept))
	}
}

func TestBackoffCap(t *testing.T) {
	if d := BackoffDelay(10, func() float64 { return 0.999999 }); d > RetryMaxBackoff {
		t.Fatalf("backoff %v over cap", d)
	}
}
