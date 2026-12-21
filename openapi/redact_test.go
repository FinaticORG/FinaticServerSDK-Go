package openapi

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestDebugDumpRedactsCredentialsAndBodies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":{"data":{"session_id":"sess_BODYSECRET"}}}`))
	}))
	defer srv.Close()
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := log.Writer()
	log.SetOutput(&lockedWriter{w: &buf, mu: &mu})
	defer log.SetOutput(prev)

	cfg := NewConfiguration()
	cfg.Debug = true
	cfg.HTTPClient = srv.Client()
	api := NewAPIClient(cfg)
	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"webhookSecret":"whsec_BODYSECRET"}`))
	req.Header.Set("X-Api-Key", "fntc_live_HEADERSECRET")
	req.Header.Set("X-Session-Id", "sess_HEADERSECRET")
	req.Header.Set("Authorization", "Bearer HEADERSECRET")
	resp, err := api.callAPI(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	mu.Lock()
	out := buf.String()
	mu.Unlock()
	if strings.Contains(out, "SECRET") {
		t.Fatalf("debug log leaks: %s", out)
	}
	if !strings.Contains(out, "X-Api-Key: [REDACTED]") || !strings.Contains(out, "200 OK") {
		t.Fatalf("debug log lost its headers: %s", out)
	}
}

type lockedWriter struct {
	w  *bytes.Buffer
	mu *sync.Mutex
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
