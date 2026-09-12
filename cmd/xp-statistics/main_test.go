package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"thinkpixelxp/ledger"
	"thinkpixelxp/statistics"
)

func TestAAAndPreview(t *testing.T) {
	var output bytes.Buffer
	if err := run([]string{"aa", "7", "400", "user", "binary"}, &output); err != nil {
		t.Fatal(err)
	}
	var bundle struct {
		Plan       statistics.Plan
		Projection ledger.Projection
	}
	if err := json.Unmarshal(output.Bytes(), &bundle); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XP_ORGANIZATION_ID", bundle.Plan.Scope.OrganizationID)
	t.Setenv("XP_PROJECT_ID", bundle.Plan.Scope.ProjectID)
	t.Setenv("XP_ENVIRONMENT_ID", bundle.Plan.Scope.EnvironmentID)
	dir := t.TempDir()
	plan, projection := filepath.Join(dir, "plan.json"), filepath.Join(dir, "projection.json")
	for path, v := range map[string]any{plan: bundle.Plan, projection: bundle.Projection} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	output.Reset()
	if err := run([]string{"analyze", plan, projection}, &output); err != nil {
		t.Fatal(err)
	}
	var r statistics.Result
	if err := json.Unmarshal(output.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Health.DecisionGrade || r.Arms[0].Assigned+r.Arms[1].Assigned != 400 {
		t.Fatal(r)
	}
	t.Setenv("XP_PROJECT_ID", "other")
	if err := run([]string{"analyze", plan, projection}, &output); err == nil {
		t.Fatal("scope bypass")
	}
	if err := os.WriteFile(plan, []byte(`{"schema_version":"1.0.0","schema_version":"1.0.0"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := read(plan, statistics.PlanSchema, &bundle.Plan); err == nil {
		t.Fatal("duplicate fields accepted")
	}
	if err := run([]string{"aa", "7", "0", "user", "binary"}, &output); err == nil {
		t.Fatal("invalid generator size")
	}
	if err := run([]string{"analyze", plan, projection, "claim-closed"}, &output); err == nil {
		t.Fatal("closure self assertion accepted")
	}
}
