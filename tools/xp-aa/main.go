// xp-aa produces external synthetic inputs for statistics qualification.
package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"strconv"
	"time"

	"thinkpixelxp/ledger"
	"thinkpixelxp/statistics"
)

func main() {
	if len(os.Args) != 5 {
		log.Fatal("usage: xp-aa SEED N request|user|session|workflow_instance binary|continuous")
	}
	seed, err := strconv.ParseUint(os.Args[1], 10, 64)
	if err != nil {
		log.Fatal("invalid seed")
	}
	n, err := strconv.Atoi(os.Args[2])
	if err != nil {
		log.Fatal("invalid sample size")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	p, s, err := statistics.GenerateAA(ctx, seed, n, os.Args[3], os.Args[4])
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(struct {
		Plan       statistics.Plan   `json:"plan"`
		Projection ledger.Projection `json:"projection"`
	}{p, s}); err != nil {
		log.Fatal(err)
	}
}
