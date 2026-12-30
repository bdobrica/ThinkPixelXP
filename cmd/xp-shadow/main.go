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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := shadow.Run(ctx, os.Getenv("XP_SHADOW_CONFIG")); err != nil {
		log.Fatal(err)
	}
}
