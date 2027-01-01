// xp-aa produces external synthetic inputs for statistics qualification.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"thinkpixelxp/ledger"
	"thinkpixelxp/statistics"
)

func main() {
	nextCount := flag.Int("next", 0, "also commit a later synthetic projection with this many subjects")
	diagnostics := flag.Bool("diagnostics", false, "include exposure traces and one observed guardrail metric")
	flag.Parse()
	if flag.NArg() != 4 {
		log.Fatal("usage: xp-aa [-diagnostics] [-next LATER_N] SEED N request|user|session|workflow_instance binary|continuous")
	}
	seed, err := strconv.ParseUint(flag.Arg(0), 10, 64)
	if err != nil {
		log.Fatal("invalid seed")
	}
	n, err := strconv.Atoi(flag.Arg(1))
	if err != nil {
		log.Fatal("invalid sample size")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	unit, kind := flag.Arg(2), flag.Arg(3)
	p, s, err := statistics.GenerateAAFixture(ctx, seed, n, unit, kind, *diagnostics)
	if err != nil {
		log.Fatal(err)
	}
	bundle := struct {
		Plan           statistics.Plan    `json:"plan"`
		Projection     ledger.Projection  `json:"projection"`
		NextProjection *ledger.Projection `json:"next_projection,omitempty"`
	}{Plan: p, Projection: s}
	if *nextCount != 0 {
		if *nextCount <= n {
			log.Fatal("next sample size must exceed the initial sample size")
		}
		_, next, err := statistics.GenerateAAFixture(ctx, seed, *nextCount, unit, kind, *diagnostics)
		if err != nil {
			log.Fatal(err)
		}
		if err := commitGenerations(ctx, &bundle.Projection, &next); err != nil {
			log.Fatal(err)
		}
		bundle.NextProjection = &next
	}
	if err := json.NewEncoder(os.Stdout).Encode(bundle); err != nil {
		log.Fatal(err)
	}
}

func commitGenerations(ctx context.Context, first, next *ledger.Projection) error {
	dir, err := os.MkdirTemp("", "xp-aa-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	store, err := ledger.Open(filepath.Join(dir, "ledger.db"), first.Scope, 64<<20)
	if err != nil {
		return err
	}
	defer store.Close()

	var revision uint64
	for _, projection := range []*ledger.Projection{first, next} {
		projection.Revision = revision
		if err := store.Commit(ctx, *projection); err != nil {
			return err
		}
		*projection, err = store.Load()
		if err != nil {
			return err
		}
		revision = projection.Revision
	}
	return nil
}
