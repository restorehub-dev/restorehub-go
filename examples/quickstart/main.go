// Command quickstart lists your servers.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	restorehub "github.com/restorehub-dev/restorehub-go"
)

func main() {
	ctx := context.Background()
	c := restorehub.NewClient(os.Getenv("RESTOREHUB_API_KEY"))
	for server, err := range c.Servers.IterServers(ctx, nil) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(string(server))
	}
	_, err := c.Backups.CreateBackups(ctx, "SERVER_ID", map[string]any{})
	var apiErr *restorehub.APIError
	if errors.Is(err, restorehub.ErrPlan) && errors.As(err, &apiErr) {
		fmt.Println("upgrade to", apiErr.RequiredPlan, apiErr.UpgradeURL)
	}
}
