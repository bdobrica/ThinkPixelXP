// xp-statistics reads operator-owned snapshot files. It has no network or write
// authority and never infers evidence closure from the current wall clock.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"time"

	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/statistics"
)

func run(args []string, output io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if len(args) == 3 && args[0] == "analyze" {
		p, s, err := statistics.ReadPreviewInputs(args[1], args[2])
		if err != nil {
			return err
		}
		scope := xp.Scope{OrganizationID: os.Getenv("XP_ORGANIZATION_ID"), ProjectID: os.Getenv("XP_PROJECT_ID"), EnvironmentID: os.Getenv("XP_ENVIRONMENT_ID")}
		r, err := statistics.Analyze(ctx, scope, p, s, time.Now().UTC().Format(time.RFC3339Nano), nil)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(r)
	}
	return errors.New("usage: xp-statistics analyze PLAN.json PROJECTION.json")
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}
