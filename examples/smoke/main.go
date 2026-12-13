// Smoke test against the Prism mock (mock/run.sh server). CI runs it.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	finatic "github.com/FinaticORG/FinaticServerSDK-Go"
)

func main() {
	ctx := context.Background()
	base := os.Getenv("FINATIC_BASE_URL")
	if base == "" {
		base = "http://127.0.0.1:4010"
	}
	client := finatic.New("mock-key", finatic.WithBaseURL(base), finatic.WithMaxRetries(0))
	token, err := client.GetToken(ctx)
	must(err)
	session, err := client.StartSession(ctx, "")
	must(err)
	portalURL, err := client.GetPortalURL(ctx, finatic.PortalOptions{Mode: "dark"})
	must(err)
	resp, _, err := client.API.AccountsAPI.ListAccounts(client.Context(ctx)).Execute()
	must(err)
	success := resp.GetSuccess()
	if token != "ott_mock_123" || session.SessionID != "sess_mock_123" ||
		!strings.Contains(portalURL, "mode=dark") || len(success.Data) != 2 {
		fmt.Println("SMOKE FAIL: unexpected values", token, session.SessionID, portalURL, len(success.Data))
		os.Exit(1)
	}
	fmt.Println("SMOKE OK go")
}

func must(err error) {
	if err != nil {
		fmt.Println("SMOKE FAIL:", err)
		os.Exit(1)
	}
}
