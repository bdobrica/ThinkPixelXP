package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/offline/judge"
	xp "thinkpixelxp/sdk/go/assignment"
)

func qualifyDecisionTree(t *testing.T, ctx context.Context, source string, outbox *backbone.Store,
	artifact func([]byte) xp.ArtifactReference, operatorToken string) {
	t.Helper()
	const evidence = "Refunded 15 USD to the original payment method."
	const answer = "We refunded 15 USD."
	const amountQuestion = "Does the answer state the refund amount and currency shown in the evidence?"
	const methodQuestion = "Does the answer explicitly state that the refund went to the original payment method?"
	const model = "jev-1.16.0"
	const judgeToken = "synthetic-tree-worker-token"

	var mu sync.Mutex
	var questions []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model     string            `json:"model"`
			State     map[string]string `json:"state"`
			Questions map[string]struct {
				Type         string            `json:"type"`
				Instructions string            `json:"instructions"`
				Criteria     map[string]string `json:"criteria"`
			} `json:"questions"`
		}
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&request)
		check := request.Questions["resolution"]
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/systemone" ||
			r.Header.Get("Authorization") != "Bearer "+judgeToken || r.Header.Get("Traceparent") == "" ||
			request.Model != model || len(request.State) != 2 || request.State["evidence"] != evidence ||
			request.State["answer"] != answer || len(request.Questions) != 1 || check.Type != "choice" ||
			len(check.Criteria) != 2 || check.Criteria["pass"] == "" || check.Criteria["fail"] == "" {
			t.Error("invalid per-check Jev request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var choice string
		switch check.Instructions {
		case amountQuestion:
			choice = "pass"
		case methodQuestion:
			choice = "fail"
		default:
			t.Error("unexpected question sent to Jev")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		questions = append(questions, check.Instructions)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"model":%q,"answers":{"resolution":{"type":"choice","choice":%q}}}`, model, choice)
	}))
	defer provider.Close()

	dir := t.TempDir()
	write := func(name, value string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := func(path string) []byte {
		t.Helper()
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	doc, err := contracts.Validate(contracts.Semantic+"EventEnvelope", read(source))
	if err != nil {
		t.Fatal(err)
	}
	target := doc["payload"].(map[string]any)["target"].(map[string]any)
	input := artifact(wire(t, map[string]any{"execution_id": target["execution_id"], "evidence": evidence, "answer": answer}))
	t.Setenv("JUDGE_SOURCE", source)
	t.Setenv("JUDGE_INPUT_DIGEST", input.Digest)
	t.Setenv("JUDGE_PUBLISH_TOKEN_FILE", write("publish.token", operatorToken))
	t.Setenv("XP_JUDGE_JEV_TOKEN_FILE", write("jev.token", judgeToken))
	t.Setenv("XP_JUDGE_JEV_URL", provider.URL)
	t.Setenv("XP_JUDGE_QUEUE", filepath.Join(dir, "judge.db"))
	t.Setenv("XP_JUDGE_OTLP_TRACES_URL", "")
	t.Setenv("XP_JUDGE_MAX_CHECKS", "")

	command := exec.CommandContext(ctx, "sh", "-eu", "-c", documentedBlock(t, "judge.md", "judge-tree-acceptance", "sh"))
	command.Dir = dir
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("decision tree judge quick start: %v\n%s", err, output)
	}

	saved := bytes.TrimSpace(read(filepath.Join(dir, "judgment.json")))
	event, err := contracts.Validate(contracts.Semantic+"EventEnvelope", saved)
	if err != nil {
		t.Fatal(err)
	}
	payload := event["payload"].(map[string]any)
	if event["execution_purpose"] != "evaluation" || !contracts.EqualValue(target, payload["target"]) ||
		payload["score"] != false || payload["status"] != "completed" ||
		!contracts.EqualValue(payload["evaluator"], map[string]any{"evaluator_id": "refund-check", "evaluator_version": json.Number("1")}) {
		t.Fatal("published judgment lost its trial, score or evaluator provenance")
	}
	retained, found, err := outbox.Get(event["event_id"].(string))
	if err != nil || !found || !bytes.Equal(saved, retained.Body) || bytes.Contains(saved, []byte(answer)) {
		t.Fatal("published judgment did not preserve the redacted durable evaluation")
	}

	readPath := func(body []byte) judge.Path {
		t.Helper()
		if _, err := contracts.Validate(judge.TreeSchema+"Path", body); err != nil {
			t.Fatalf("invalid decision path: %v", err)
		}
		var path judge.Path
		if err := json.Unmarshal(body, &path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	basic := readPath(read(filepath.Join(dir, "basic.json")))
	strict := readPath(read(filepath.Join(dir, "strict.json")))
	if basic.Score == nil || !*basic.Score || basic.InputDigest != input.Digest ||
		!reflect.DeepEqual(basic.Steps, []judge.Step{{Check: "refund-amount", Answer: "pass", Next: "pass"}}) ||
		strict.Score == nil || *strict.Score || strict.InputDigest != input.Digest ||
		strict.JudgeDigest != objectstore.Digest(read(filepath.Join(dir, "judge.json"))) ||
		!reflect.DeepEqual(strict.Steps, []judge.Step{
			{Check: "refund-amount", Answer: "pass", Next: "payment-method"},
			{Check: "payment-method", Answer: "fail", Next: "fail"},
		}) {
		t.Fatal("the additional question did not explain the verdict change on the same input")
	}

	refs := payload["artifacts"].([]any)
	pathRef := refs[len(refs)-1].(map[string]any)
	if pathRef["media_type"] != judge.PathMediaType || pathRef["digest"] != objectstore.Digest(wire(t, strict)) ||
		!bytes.HasSuffix(bytes.TrimSpace(output), bytes.TrimSpace(read(filepath.Join(dir, "strict.json")))) {
		t.Fatal("the published evidence did not retain and retrieve the expected decision path")
	}
	mu.Lock()
	defer mu.Unlock()
	wantQuestions := []string{amountQuestion, amountQuestion, methodQuestion, amountQuestion, methodQuestion}
	if !reflect.DeepEqual(questions, wantQuestions) {
		t.Fatalf("Jev calls did not follow the configured path: %v", questions)
	}
	t.Log("same refund trial passed the amount check and failed after the payment-method check was added")
}
