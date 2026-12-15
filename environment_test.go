package finatic

import "testing"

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
