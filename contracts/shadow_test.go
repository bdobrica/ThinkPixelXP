package contracts

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestShadowWorkspaceWireCompatibility(t *testing.T) {
	const original = "urn:thinkpixel:xp:shadow:1.0.0#/$defs/"
	example := func(name string) []byte {
		t.Helper()
		raw, err := os.ReadFile("shadow/v1/examples/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	deny := example("deny-turn")
	write := example("workspace-turn")
	receipt := example("workspace-receipt")
	without := func(raw []byte, key string) []byte {
		t.Helper()
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		delete(doc, key)
		updated, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return updated
	}
	failed := bytes.ReplaceAll(without(receipt, "reply"), []byte(`"completed"`), []byte(`"failed"`))
	for schema, raw := range map[string][]byte{
		original + "Turn": deny, ShadowWorkspace + "Turn": write, ShadowWorkspace + "Receipt": receipt,
	} {
		if _, err := Validate(schema, raw); err != nil {
			t.Fatalf("%s rejected its example: %v", schema, err)
		}
	}
	for _, invalid := range []struct {
		name, schema string
		raw          []byte
	}{
		{"older release on write lane", ShadowWorkspace + "Turn", deny},
		{"write request on older lane", original + "Turn", write},
		{"new receipt on older lane", original + "Receipt", receipt},
		{"path traversal", ShadowWorkspace + "Turn", bytes.ReplaceAll(write, []byte(`"status.txt"`), []byte(`"../status.txt"`))},
		{"newline in filename", ShadowWorkspace + "Turn", bytes.ReplaceAll(write, []byte(`"status.txt"`), []byte(`"status.txt\n"`))},
		{"serving permission", ShadowWorkspace + "Turn", bytes.ReplaceAll(write, []byte(`"deny"`), []byte(`"runtime_authorized"`))},
		{"unconfirmed write", ShadowWorkspace + "Receipt", without(receipt, "workspace")},
		{"observation on failed receipt", ShadowWorkspace + "Receipt", failed},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			if _, err := Validate(invalid.schema, invalid.raw); err == nil {
				t.Fatal("invalid shadow document accepted")
			}
		})
	}
	if _, err := Validate(ShadowWorkspace+"Receipt", without(failed, "workspace")); err != nil {
		t.Fatalf("failed receipt without an observation was rejected: %v", err)
	}
}

func TestShadowDiagnosticsWireCompatibility(t *testing.T) {
	const original = "urn:thinkpixel:xp:shadow:1.0.0#/$defs/"
	const diagnosticsFixture = `{"events":[{"kind":"tool","tool_id":"write-ticket","outcome":"denied"}],"truncated":false}`
	read := func(name string) []byte {
		t.Helper()
		raw, err := os.ReadFile("shadow/v1/examples/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	turn := read("diagnostics-turn")
	receipt := read("diagnostics-receipt")
	for schema, raw := range map[string][]byte{
		ShadowDiagnostics + "Turn": turn, ShadowDiagnostics + "Receipt": receipt,
		original + "Turn": read("deny-turn"), ShadowWorkspace + "Receipt": read("workspace-receipt"),
	} {
		if _, err := Validate(schema, raw); err != nil {
			t.Fatalf("%s rejected its example: %v", schema, err)
		}
	}
	var terminal map[string]json.RawMessage
	if err := json.Unmarshal(receipt, &terminal); err != nil {
		t.Fatal(err)
	}
	delete(terminal, "reply")
	terminal["outcome"] = json.RawMessage(`"failed"`)
	failed, err := json.Marshal(terminal)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(ShadowDiagnostics+"Receipt", failed); err != nil {
		t.Fatalf("failed receipt lost its diagnostics: %v", err)
	}
	delete(terminal, "diagnostics")
	missing, err := json.Marshal(terminal)
	if err != nil {
		t.Fatal(err)
	}
	const toolEvent = `{"kind":"tool","tool_id":"write-ticket","outcome":"denied"}`
	tooMany := []byte(strings.Replace(diagnosticsFixture, toolEvent, strings.TrimSuffix(strings.Repeat(toolEvent+",", 33), ","), 1))
	for _, invalid := range []struct {
		name, schema string
		raw          []byte
	}{
		{"older runtime receipt", ShadowDiagnostics + "Receipt", read("workspace-receipt")},
		{"older schema rejects diagnostics", original + "Receipt", bytes.ReplaceAll(receipt, []byte(`"1.2.0"`), []byte(`"1.0.0"`))},
		{"serving authority", ShadowDiagnostics + "Turn", bytes.ReplaceAll(turn, []byte(`"deny"`), []byte(`"runtime_authorized"`))},
		{"missing diagnostics", ShadowDiagnostics + "Receipt", missing},
		{"tool arguments", ShadowDiagnostics + "Receipt", bytes.ReplaceAll(receipt, []byte(`"outcome": "denied"`), []byte(`"outcome": "denied", "arguments": {}`))},
		{"provider URL", ShadowDiagnostics + "Receipt", bytes.ReplaceAll(receipt, []byte(`"ticket-primary"`), []byte(`"https://gateway.local/primary"`))},
		{"oversized event list", ShadowDiagnostics + "Diagnostics", tooMany},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			if _, err := Validate(invalid.schema, invalid.raw); err == nil {
				t.Fatal("invalid shadow document accepted")
			}
		})
	}
}
