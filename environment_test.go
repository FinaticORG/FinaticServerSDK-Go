package finatic

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestResolveEnvironment(t *testing.T) {
	t.Setenv("FINATIC_API_ENVIRONMENT", "")
	cases := []struct {
		name     string
		key      string
		explicit Environment
		want     Environment
	}{
		{"sandbox key infers sandbox", "fntc_sandbox_abc", "", EnvironmentSandbox},
		{"live key defaults to live", "fntc_live_abc", "", EnvironmentLive},
		{"unknown key defaults to live", "key_123", "", EnvironmentLive},
		{"explicit override wins over sandbox key", "fntc_sandbox_abc", EnvironmentLive, EnvironmentLive},
		{"explicit sandbox with live key", "fntc_live_abc", EnvironmentSandbox, EnvironmentSandbox},
	}
	for _, c := range cases {
		if got := ResolveEnvironment(c.key, c.explicit); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestResolveEnvironmentFromEnvVar(t *testing.T) {
	t.Setenv("FINATIC_API_ENVIRONMENT", "sandbox")
	if got := ResolveEnvironment("fntc_live_abc", ""); got != EnvironmentSandbox {
		t.Fatalf("got %q", got)
	}
	t.Setenv("FINATIC_API_ENVIRONMENT", "live")
	if got := ResolveEnvironment("fntc_sandbox_abc", ""); got != EnvironmentLive {
		t.Fatalf("got %q", got)
	}
}

func TestClientEnvironmentAndHeader(t *testing.T) {
	t.Setenv("FINATIC_API_ENVIRONMENT", "")
	var got string
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"POST /api/v1/session/init": func(r *http.Request) (int, string) {
			got = r.Header.Get("X-Finatic-Environment")
			return 200, envelope(map[string]string{"one_time_token": "x", "expires_at": "2026-12-12T12:00:00Z"}, nil)
		},
	})
	cases := []struct {
		key  string
		opts []Option
		want Environment
	}{
		{"fntc_sandbox_abc", nil, EnvironmentSandbox},
		{"fntc_live_abc", nil, EnvironmentLive},
		{"fntc_sandbox_abc", []Option{WithEnvironment(EnvironmentLive)}, EnvironmentLive},
	}
	for _, tc := range cases {
		c := New(tc.key, append(tc.opts, WithBaseURL(srv.URL), WithMaxRetries(0))...)
		if c.Environment() != tc.want {
			t.Fatalf("%s: environment %q want %q", tc.key, c.Environment(), tc.want)
		}
		if _, err := c.GetToken(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got != string(tc.want) {
			t.Fatalf("header %q want %q", got, tc.want)
		}
	}
}

func TestWithTimeout(t *testing.T) {
	srv, _ := fakeAPI(t, map[string]func(r *http.Request) (int, string){
		"POST /api/v1/session/init": func(r *http.Request) (int, string) {
			time.Sleep(300 * time.Millisecond)
			return 200, envelope(map[string]string{"one_time_token": "x", "expires_at": "2026-12-12T12:00:00Z"}, nil)
		},
	})
	c := New("k", WithBaseURL(srv.URL), WithMaxRetries(0), WithTimeout(50*time.Millisecond))
	if _, err := c.GetToken(context.Background()); err == nil {
		t.Fatal("expected timeout")
	}
}
