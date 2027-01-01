package statistics

import (
	"encoding/json"
	"errors"
	"io"
	"os"

	"thinkpixelxp/contracts"
	"thinkpixelxp/ledger"
)

// ReadPreviewInputs loads bounded, operator-owned analysis files for Analyze.
func ReadPreviewInputs(planFile, projectionFile string) (Plan, ledger.Projection, error) {
	var plan Plan
	var projection ledger.Projection
	if err := readInput(planFile, PlanSchema, &plan); err != nil {
		return plan, projection, err
	}
	err := readInput(projectionFile, "urn:thinkpixel:xp:ledger-projection:1.0.0", &projection)
	return plan, projection, err
}

func readInput(path, schema string, out any) error {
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
