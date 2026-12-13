// Quick start: mint a token for a Client SDK, start a session, read accounts.
//
//	FINATIC_API_KEY=fntc_sandbox_... go run ./examples/quickstart
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	finatic "github.com/FinaticORG/FinaticServerSDK-Go"
)

func main() {
	ctx := context.Background()
	client := finatic.New(os.Getenv("FINATIC_API_KEY"), finatic.WithEnvironment(finatic.EnvironmentSandbox))

	// Browser/mobile Client SDKs: hand them this 90-second token, never the API key.
	token, err := client.GetToken(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("one-time token:", token)

	// Redirect flow: start a portal session, then send the user to Connect.
	if _, err := client.StartSession(ctx, ""); err != nil {
		log.Fatal(err)
	}
	portalURL, err := client.GetPortalURL(ctx, finatic.PortalOptions{Mode: "dark"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("send the user to:", portalURL)

	// After account.grant.created, start a session for that portal user and read.
	userID := os.Getenv("FINATIC_USER_ID")
	if userID == "" {
		return
	}
	session, err := client.StartSession(ctx, userID)
	if err != nil {
		log.Fatal(err)
	}
	if !session.Authenticated {
		log.Fatalf("session is %s, not authenticated", session.Status)
	}
	accounts, _, err := client.API.AccountsAPI.ListAccounts(client.Context(ctx)).Execute()
	if err != nil {
		log.Fatal(err)
	}
	success := accounts.GetSuccess()
	for _, account := range success.Data {
		accountID, _ := account["accountId"].(string)
		fmt.Println("account", accountID)
		for position, err := range client.IteratePositions(ctx, accountID, 0) {
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println("  position", position.SecurityId, position.Quantity)
		}
	}
}
