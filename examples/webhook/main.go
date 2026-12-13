// Webhook receiver: verify the signature and replay window, dedupe on eventId.
//
//	FINATIC_WEBHOOK_SECRET=... go run ./examples/webhook
package main

import (
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"sync"

	finatic "github.com/FinaticORG/FinaticServerSDK-Go"
)

func main() {
	secret := os.Getenv("FINATIC_WEBHOOK_SECRET")
	var seen sync.Map // use a durable store in production
	http.HandleFunc("/webhooks/finatic", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "body", http.StatusBadRequest)
			return
		}
		event, err := finatic.VerifyWebhook(body, r.Header, secret)
		var verr *finatic.WebhookVerificationError
		if errors.As(err, &verr) {
			http.Error(w, verr.Reason, http.StatusBadRequest)
			return
		} else if err != nil {
			http.Error(w, "error", http.StatusInternalServerError)
			return
		}
		if _, dup := seen.LoadOrStore(event.EventId, true); dup {
			w.WriteHeader(http.StatusOK)
			return
		}
		log.Printf("%s %s", event.EventType, event.EventId)
		if event.SyncSummary != nil {
			log.Printf("  batch %s -> %s", event.SyncSummary.BatchId, event.SyncSummary.Result.ResourceUrl)
		}
		w.WriteHeader(http.StatusOK)
	})
	log.Fatal(http.ListenAndServe(":8080", nil))
}
