// xp-analytics uses operator-owned credentials and an explicit scope. It is not
// an unauthenticated HTTP API; services embed the query port behind their auth.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"time"

	"thinkpixelxp/analytics/clickhouse"
	xp "thinkpixelxp/sdk/go/assignment"
)

func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: xp-analytics migrate|health|operations|units|trace TRACE_ID")
	}
	scope := xp.Scope{OrganizationID: os.Getenv("XP_ORGANIZATION_ID"), ProjectID: os.Getenv("XP_PROJECT_ID"), EnvironmentID: os.Getenv("XP_ENVIRONMENT_ID")}
	client, err := clickhouse.FromEnvironment(scope)
	if err != nil {
		return err
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	mode := os.Args[1]
	if mode == "migrate" && len(os.Args) == 2 {
		return client.Migrate(ctx)
	}
	if mode == "trace" && len(os.Args) == 3 {
		generation, facts, err := client.TraceAssignments(ctx, scope, os.Args[2])
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(struct {
			SchemaVersion string                `json:"schema_version"`
			Provisional   bool                  `json:"provisional"`
			Generation    clickhouse.Generation `json:"generation"`
			Assignments   any                   `json:"assignments"`
		}{"1.0.0", true, generation, facts})
	}
	tables := map[string]string{"health": "health_v1", "operations": "operations_v1", "units": "units_v1"}
	if table, ok := tables[mode]; ok && len(os.Args) == 2 {
		result, err := client.Read(ctx, scope, table)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	return errors.New("invalid analytical command")
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
