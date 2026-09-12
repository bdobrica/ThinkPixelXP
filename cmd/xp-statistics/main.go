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
	"strconv"
	"time"

	"thinkpixelxp/contracts"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/statistics"
)

func read(path, schema string, out any) error {
	f, err := os.Open(path)
	if err != nil {
		return errors.New("cannot open analysis input")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (64<<20)+1))
	if err != nil || len(b) > 64<<20 {
		return errors.New("analysis input exceeds bounds or cannot be read")
	}
	v, err := contracts.Validate(schema, b)
	if err != nil {
		return errors.New("analysis input violates contract")
	}
	// Normalize schema-valid JSON integer notation before decoding Go integers.
	b, err = json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func run(args []string, output io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if len(args) == 5 && args[0] == "aa" {
		seed, err := strconv.ParseUint(args[1], 10, 64)
		if err != nil {
			return errors.New("invalid seed")
		}
		n, err := strconv.Atoi(args[2])
		if err != nil {
			return errors.New("invalid sample size")
		}
		p, s, err := statistics.GenerateAA(ctx, seed, n, args[3], args[4])
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(struct {
			Plan       statistics.Plan   `json:"plan"`
			Projection ledger.Projection `json:"projection"`
		}{p, s})
	}
	if len(args) == 3 && args[0] == "analyze" {
		var p statistics.Plan
		var s ledger.Projection
		if err := read(args[1], statistics.PlanSchema, &p); err != nil {
			return err
		}
		if err := read(args[2], "urn:thinkpixel:xp:ledger-projection:1.0.0", &s); err != nil {
			return err
		}
		scope := xp.Scope{OrganizationID: os.Getenv("XP_ORGANIZATION_ID"), ProjectID: os.Getenv("XP_PROJECT_ID"), EnvironmentID: os.Getenv("XP_ENVIRONMENT_ID")}
		r, err := statistics.Analyze(ctx, scope, p, s, time.Now().UTC().Format(time.RFC3339Nano), nil)
		if err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(r)
	}
	return errors.New("usage: xp-statistics analyze PLAN.json PROJECTION.json | aa SEED N request|user|session|workflow_instance binary|continuous")
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}
