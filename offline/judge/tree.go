package judge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/sdk/go/telemetry"
)

const (
	TreeSchema    = "urn:thinkpixel:xp:judge-tree:1.0.0#/$defs/"
	TreeAdapter   = "thinkpixel-xp-jev-tree"
	TreeVersion   = "1.0.0"
	TreeMediaType = "application/vnd.thinkpixel.xp.judge-tree+json"
	PathMediaType = "application/vnd.thinkpixel.xp.judge-path+json"
)

type Definition struct {
	Model  string  `json:"model"`
	Checks []Check `json:"checks"`
	digest string
	index  map[string]int
}

type Check struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	PassWhen string `json:"pass_when"`
	FailWhen string `json:"fail_when"`
	OnPass   string `json:"on_pass"`
	OnFail   string `json:"on_fail"`
}

func ParseDefinition(body []byte, maxChecks int) (Definition, error) {
	doc, err := contracts.Validate(TreeSchema+"Definition", body)
	if err != nil {
		return Definition{}, errors.New("invalid judge file: supply schema_version 1.0.0, an exact Jev model, and named checks")
	}
	var d Definition
	_ = json.Unmarshal(wire(doc), &d)
	if len(d.Checks) > maxChecks {
		return Definition{}, fmt.Errorf("judge file exceeds XP_JUDGE_MAX_CHECKS (%d)", maxChecks)
	}
	d.digest = objectstore.Digest(body)
	d.index = make(map[string]int, len(d.Checks))
	for i, check := range d.Checks {
		if _, exists := d.index[check.ID]; exists || check.ID == "pass" || check.ID == "fail" {
			return Definition{}, fmt.Errorf("duplicate or reserved judge check ID %q", check.ID)
		}
		if strings.TrimSpace(check.Question) == "" {
			return Definition{}, fmt.Errorf("judge check %q needs a question", check.ID)
		}
		d.index[check.ID] = i
	}
	for i := range d.Checks {
		check := &d.Checks[i]
		if check.PassWhen == "" {
			check.PassWhen = "The answer satisfies the check according to the supplied evidence."
		}
		if check.FailWhen == "" {
			check.FailWhen = "The answer does not satisfy the check, or the supplied evidence does not establish that it does."
		}
		if check.OnPass == "" {
			check.OnPass = "pass"
			if i+1 < len(d.Checks) {
				check.OnPass = d.Checks[i+1].ID
			}
		}
		if check.OnFail == "" {
			check.OnFail = "fail"
		}
		for _, next := range []string{check.OnPass, check.OnFail} {
			if next != "pass" && next != "fail" && d.index[next] <= i {
				return Definition{}, fmt.Errorf("judge check %q must branch to a later check or a verdict", check.ID)
			}
		}
	}
	return d, nil
}

type Path struct {
	SchemaVersion string `json:"schema_version"`
	JudgeDigest   string `json:"judge_digest"`
	InputDigest   string `json:"input_digest"`
	Model         string `json:"model"`
	Steps         []Step `json:"steps"`
	Status        string `json:"status"`
	Score         *bool  `json:"score,omitempty"`
	FailureCode   string `json:"failure_code,omitempty"`
	FailedCheck   string `json:"failed_check,omitempty"`
}

type Step struct {
	Check  string `json:"check"`
	Answer string `json:"answer"`
	Next   string `json:"next"`
}

func (w Worker) walk(ctx context.Context, job Job, prepared Prepared) Path {
	ctx, cancel := context.WithTimeout(ctx, w.InferenceTimeout)
	defer cancel()
	d := prepared.tree
	path := Path{
		SchemaVersion: TreeVersion, JudgeDigest: d.digest, InputDigest: job.Input.Digest,
		Model: d.Model, Steps: make([]Step, 0, len(d.Checks)),
	}
	for next := d.Checks[0].ID; ; {
		check := d.Checks[d.index[next]]
		request := prepared.request
		request.Question = check.Question
		request.Pass, request.Fail = check.PassWhen, check.FailWhen
		callCtx, span := w.Tracer.Start(ctx, "xp.judge.check", trace.WithSpanKind(trace.SpanKindClient),
			trace.WithAttributes(telemetry.Purpose.String("evaluation"), attribute.String("xp.judge.check_id", check.ID)))
		answer, err := w.Adapter.Judge(callCtx, request)
		span.End()
		if err != nil {
			path.Status, path.FailureCode, path.FailedCheck = "failed", "judge_call_failed", check.ID
			return path
		}
		step := Step{Check: check.ID, Answer: "fail", Next: check.OnFail}
		if answer {
			step.Answer, step.Next = "pass", check.OnPass
		}
		path.Steps = append(path.Steps, step)
		if step.Next == "pass" || step.Next == "fail" {
			score := step.Next == "pass"
			if prepared.schema != nil && prepared.schema.Validate(score) != nil {
				path.Status, path.FailureCode = "failed", "judge_score_schema_mismatch"
				return path
			}
			path.Status, path.Score = "completed", &score
			return path
		}
		next = step.Next
	}
}

func (w Worker) Try(ctx context.Context, job Job, definition Definition) (Path, error) {
	if err := w.Adapter.ValidateBinding(Binding{Adapter: TreeAdapter, Version: TreeVersion, Model: definition.Model}); err != nil {
		return Path{}, err
	}
	request, err := w.input(ctx, job)
	if err != nil {
		return Path{}, err
	}
	request.Model = definition.Model
	ctx, span := w.start(ctx)
	defer span.End()
	return w.walk(ctx, job, Prepared{request: request, tree: &definition}), nil
}
