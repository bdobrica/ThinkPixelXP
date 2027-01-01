// xp-shadow serves control turns with optional asynchronous shadow comparisons.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"thinkpixelxp/shadow"
)

func main() {
	path := os.Getenv("XP_SHADOW_CONFIG")
	if len(os.Args) == 2 && os.Args[1] == "provision-breaker" {
		if err := shadow.ProvisionBreaker(path); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) != 1 {
		log.Fatal("usage: xp-shadow [provision-breaker]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := shadow.Run(ctx, path); err != nil {
		log.Fatal(err)
	}
}
