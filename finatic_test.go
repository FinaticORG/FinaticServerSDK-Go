package finatic

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func envelope(data interface{}, meta interface{}) string {
	b, _ := json.Marshal(map[string]interface{}{"success": map[string]interface{}{"data": data, "meta": meta}, "error": nil, "trace_id": "t"})
	return string(b)
}

// fakeAPI serves session init/start/portal and records request headers.
func fakeAPI(t *testing.T, routes map[string]func(r *http.Request) (int, string)) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var seen []*http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Clone(context.Background()))
		route, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(404)
			return
		}
		status, body := route(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &seen
}

func sessionRoutes(userID string) map[string]func(r *http.Request) (int, string) {
	return map[string]func(r *http.Request) (int, string){
		"POST /api/v1/session/init": func(r *http.Request) (int, string) {
			if r.Header.Get("x-api-key") != "key_123" {
				return 401, `{"error":{"message":"bad key","code":"unauthorized"},"trace_id":"t"}`
			}
			return 200, envelope(map[string]string{"one_time_token": "ott_1", "expires_at": "2026-12-12T12:00:00Z"}, nil)
		},
		"POST /api/v1/session/start": func(r *http.Request) (int, string) {
			if r.Header.Get("One-Time-Token") != "ott_1" {
				return 401, `{"error":{"message":"bad token"}}`
			}
			data := map[string]interface{}{"session_id": "sess_1", "company_id": "co_1", "status": "active", "expires_at": "2026-12-12T13:00:00Z"}
			if userID != "" {
				data["user_id"] = userID
			}
			return 200, envelope(data, nil)
		},
		"GET /api/v1/session/portal": func(r *http.Request) (int, string) {
			if r.Header.Get("x-session-id") != "sess_1" {
				return 401, `{"error":{"message":"no session"}}`
			}
			return 200, envelope(map[string]string{"portal_url": "https://connect.finatic.dev/portal/tok?x=1"}, nil)
		},
	}
}

func TestStartSessionAndHeaders(t *testing.T) {
	srv, seen := fakeAPI(t, sessionRoutes("user_1"))
	c := New("key_123", WithBaseURL(srv.URL), WithEnvironment(EnvironmentSandbox), WithMaxRetries(0))
	s, err := c.StartSession(context.Background(), "user_1")
	if err != nil {
		t.Fatal(err)
	}
	if s.SessionID != "sess_1" || !s.Authenticated || s.UserID != "user_1" || c.SessionID() != "sess_1" {
		t.Fatalf("session = %+v", s)
	}
	for _, r := range *seen {
		if r.Header.Get(SDKHeaderName) != SDKHeaderValue {
			t.Fatalf("%s missing %s", r.URL.Path, SDKHeaderName)
		}
		if r.Header.Get("X-Finatic-Environment") != "sandbox" {
			t.Fatalf("%s missing environment header", r.URL.Path)
		}
	}
	if (*seen)[1].Header.Get("x-api-key") != "" {
		t.Fatal("session/start must not carry the API key")
	}
}

func TestStartSessionWithoutUserIsNotAuthenticated(t *testing.T) {
	srv, _ := fakeAPI(t, sessionRoutes(""))
	c := New("key_123", WithBaseURL(srv.URL))
	s, err := c.StartSession(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Authenticated || s.UserID != "" {
		t.Fatalf("portal-only session reported authenticated: %+v", s)
	}
}

func TestGetTokenAPIError(t *testing.T) {
	srv, _ := fakeAPI(t, sessionRoutes(""))
	_, err := New("wrong", WithBaseURL(srv.URL)).GetToken(context.Background())
	if err == nil || !strings.Contains(err.Error(), "unauthorized") || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err = %v", err)
	}
}

func TestGetPortalURL(t *testing.T) {
	srv, _ := fakeAPI(t, sessionRoutes(""))
	c := New("key_123", WithBaseURL(srv.URL))
	if _, err := c.GetPortalURL(context.Background(), PortalOptions{}); err == nil {
		t.Fatal("portal URL before a session must fail")
	}
	if _, err := c.StartSession(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	got, err := c.GetPortalURL(context.Background(), PortalOptions{
		Mode: "dark", Theme: "default", Brokers: []string{"alpaca"}, Kind: "broker",
		AssetClasses: []string{"equity", "crypto", "equity"}, Capabilities: []string{"trading"},
		Stage: []string{"production", "beta"}, Email: "a@b.co",
	})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(got)
	q := u.Query()
	brokers, _ := base64.StdEncoding.DecodeString(q.Get("brokers"))
	want := map[string]string{"x": "1", "mode": "dark", "theme": "default", "type": "broker", "asset_classes": "equity,crypto",
		"functional_capabilities": "trading", "stage": "production,beta", "email": "a@b.co"}
	for k, v := range want {
		if q.Get(k) != v {
			t.Fatalf("%s = %q, want %q (%s)", k, q.Get(k), v, got)
		}
	}
	if string(brokers) != `["alpaca"]` {
		t.Fatalf("brokers = %s", brokers)
	}
}

func TestBuildPortalURLCustomThemeAndInvalid(t *testing.T) {
	got, err := BuildPortalURL("https://connect.finatic.dev/p", PortalOptions{CustomTheme: map[string]interface{}{"primary": "#000"}})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(got)
	raw, _ := base64.StdEncoding.DecodeString(u.Query().Get("themeObject"))
	if u.Query().Get("theme") != "custom" || string(raw) != `{"primary":"#000"}` {
		t.Fatalf("custom theme: %s", got)
	}
	if _, err := BuildPortalURL("not a url", PortalOptions{}); err == nil {
		t.Fatal("invalid URL accepted")
	}
}
