// Command webhook receives Restore Hub widget webhooks.
//
//	RESTOREHUB_WEBHOOK_SECRET=whsec_... go run ./examples/webhook
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"

	restorehub "github.com/restorehub-dev/restorehub-go"
)

func main() {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		log.Printf("%s: %s", event.Type, event.Data)
	})
	http.Handle("/webhooks/restorehub", restorehub.WebhookMiddleware(os.Getenv("RESTOREHUB_WEBHOOK_SECRET"), handler))
	log.Fatal(http.ListenAndServe(":8080", nil))
}
