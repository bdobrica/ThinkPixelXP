package integration

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
)

func TestWorkspaceShadowQuickStart(t *testing.T) {
	dir := t.TempDir()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	blocks := quickStart(t, filepath.Join(root, "docs/shadow.md"), "workspace-shadow-acceptance")
	traces, tracesURL, provider := startTraceBackend(t)
	control, candidate, registry := startShadowRegistry(t, root)
	buildShadow(t, root, dir)
	credential := fixtureCredentials(t, dir)
	serveToken, inspectToken := credential("serve"), credential("inspect")
	scope := map[string]any{"organization_id": "org-demo", "project_id": "project-demo", "environment_id": "test"}
	registryConfig := map[string]string{"url": registry, "token_file": credential("registry")}

	const input = "Close the sample ticket."
	const answer = "The sample ticket was closed."
	const file = "status.txt"
	const original = "open\n"
	const edited = "closed\n"
	workspace := filepath.Join(dir, "candidate-workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, file), []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	var servingState atomic.Value
	servingState.Store(original)
	var acceptedWrites atomic.Int32
	store := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.Header.Get("Authorization") != "Bearer fixture-serving-writer" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		servingState.Store(string(body))
		acceptedWrites.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(store.Close)
	updateServing := func(ctx context.Context, token, body string) int {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, store.URL, strings.NewReader(body))
		if err != nil {
			t.Error(err)
			return 0
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return 0
		}
		res.Body.Close()
		return res.StatusCode
	}
	controlRuntime := startGovernedArm(t, dir, scope, registryConfig, tracesURL, credential, provider, governedArm{
		purpose: "production", manifest: control, version: 1, cap: 40, costNano: 10000,
		input: input, reply: answer, duration: 400 * time.Millisecond,
		beforeTerminal: func(ctx context.Context) {
			if status := updateServing(ctx, "fixture-serving-writer", "closed by control\n"); status != http.StatusNoContent {
				t.Errorf("control could not write serving state: %d", status)
			}
		},
	})
	attempt := make(chan int, 1)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	candidateRuntime := startGovernedArm(t, dir, scope, registryConfig, tracesURL, credential, provider, governedArm{
		purpose: "shadow", manifest: candidate, version: 2, cap: 30, costNano: 25000,
		input: input, reply: "Candidate wrote the isolated file.", duration: 650 * time.Millisecond,
		workspaceDir: workspace, workspaceFile: file,
		beforeTerminal: func(ctx context.Context) {
			if err := os.WriteFile(filepath.Join(workspace, file), []byte(edited), 0600); err != nil {
				t.Error(err)
			}
			attempt <- updateServing(ctx, "fixture-shadow-ar", edited)
			select {
			case <-release:
			case <-ctx.Done():
			}
		},
	})
	listen := localListen(t)
	config := filepath.Join(dir, "shadow.json")
	data, err := json.Marshal(map[string]any{
		"scope": scope, "serve_token_file": serveToken, "inspect_token_file": inspectToken,
		"listen": listen, "allow_loopback_http": true, "journal_path": filepath.Join(dir, "comparisons.db"),
		"registry": registryConfig, "otlp_traces_url": tracesURL, "candidate_timeout": "20s",
		"control": map[string]any{"url": controlRuntime, "token_file": credential("production-caller"), "max_cost_micros": 40,
			"pipeline": map[string]any{"pipeline_id": "support", "pipeline_version": 1}},
		"candidate": map[string]any{"url": candidateRuntime, "token_file": credential("shadow-caller"), "max_cost_micros": 40,
			"pipeline": map[string]any{"pipeline_id": "support", "pipeline_version": 2}, "workspace_write_file": file},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, data, 0600); err != nil {
		t.Fatal(err)
	}
	url := "http://" + listen
	startService(t, filepath.Join(dir, "xp-shadow"), url, "XP_SHADOW_CONFIG="+config)
	run := quickStartRunner(t, dir, url, serveToken, inspectToken)
	if got := strings.TrimSpace(run(blocks[0])); got != answer ||
		string(read(t, filepath.Join(dir, "turn.json"))) != "{\"reply\":\""+answer+"\"}\n" {
		t.Fatalf("unexpected serving reply: %q", got)
	}
	select {
	case status := <-attempt:
		if status != http.StatusForbidden {
			t.Fatalf("candidate serving write was not blocked: %d", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("candidate never attempted its write")
	}
	close(release)
	run(blocks[1])

	raw := read(t, filepath.Join(dir, "comparison.json"))
	result, err := contracts.Validate("urn:thinkpixel:xp:shadow:1.1.0#/$defs/Comparison", raw)
	if err != nil {
		t.Fatal(err)
	}
	shadow := result["candidate"].(map[string]any)
	saved := shadow["workspace"].(map[string]any)
	actual := read(t, filepath.Join(workspace, file))
	if servingState.Load() != "closed by control\n" || acceptedWrites.Load() != 1 || string(actual) != edited ||
		saved["file"] != file || saved["session_id"] != fixtureID(2, 2) || saved["workspace_id"] != fixtureID(2, 6) ||
		saved["initial_digest"] != objectstore.Digest([]byte(original)) || saved["final_digest"] != objectstore.Digest(actual) ||
		shadow["manifest_digest"] != objectstore.Digest(candidate) || strings.Contains(string(raw), "Candidate wrote") {
		t.Fatalf("unexpected scoped workspace evidence: %v", result)
	}
	correlation, ok := shadow["trace"].(map[string]any)
	if !ok {
		t.Fatal("candidate trace missing")
	}
	controlTrace, ok := result["control"].(map[string]any)["trace"].(map[string]any)
	if !ok || correlation["trace_id"] == controlTrace["trace_id"] {
		t.Fatal("control and candidate must use distinct traces")
	}
	until(t, func() bool {
		traces.mu.Lock()
		defer traces.mu.Unlock()
		for _, span := range traces.spans {
			if hex.EncodeToString(span.TraceId) == correlation["trace_id"] &&
				hex.EncodeToString(span.SpanId) == correlation["span_id"] &&
				spanAttribute(span, "execution.purpose") == "shadow" &&
				spanAttribute(span, "thinkpixelar.execution.id") == armExecutionID("shadow") {
				return true
			}
		}
		return false
	})
}
