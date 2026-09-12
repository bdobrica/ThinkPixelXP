package ledger

import (
	"encoding/json"
	"errors"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
)

type issue struct{ state, reason string }

func (e issue) Error() string     { return e.reason }
func reject(reason string) error  { return issue{"rejected", reason} }
func pending(reason string) error { return issue{"pending", reason} }

type event struct {
	fact         Fact
	doc, payload document
	assignment   *event
	iteration    document
}

func (e *event) purpose() string {
	if e.fact.Kind == "evaluation" {
		return str(obj(e.payload["target"])["execution_purpose"])
	}
	return str(e.doc["execution_purpose"])
}
func (e *event) execution() string {
	if e.fact.Kind == "evaluation" {
		return str(obj(e.payload["target"])["execution_id"])
	}
	return str(e.payload["execution_id"])
}
func (e *event) workflow() string { return str(e.doc["workflow_instance_id"]) }
func (e *event) correlate(a *event) {
	p := a.payload
	e.assignment = a
	e.iteration = a.iteration
	e.fact.AssignmentID = str(p["assignment_id"])
	e.fact.ExperimentID = str(p["experiment_id"])
	e.fact.ExperimentVersion = integer(p["experiment_version"])
	e.fact.VariantID = str(p["variant_id"])
	var subject xp.Subject
	_ = json.Unmarshal(wire(p["subject"]), &subject)
	e.fact.Subject = &subject
}
func classify(e *event, err error) error {
	e.fact.State = "valid"
	e.fact.Reason = ""
	if err == nil {
		return nil
	}
	var i issue
	if errors.As(err, &i) {
		e.fact.State = i.state
		e.fact.Reason = i.reason
		return nil
	}
	if errors.Is(err, ErrMissing) {
		e.fact.State = "pending"
		e.fact.Reason = "reference_missing"
		return nil
	}
	return err
}

func validateWorkflow(c *catalog, e *event, a *event) error {
	wf := e.workflow()
	if a != nil && str(obj(a.payload["subject"])["unit"]) == "workflow_instance" && wf != str(obj(a.payload["subject"])["subject_id"]) {
		return reject("workflow_identity_mismatch")
	}
	if wf == "" {
		return nil
	}
	d, err := c.get("workflows", wf, 0)
	if err != nil {
		return err
	}
	if a == nil {
		return nil
	}
	for _, p := range d["pinned_assignments"].([]any) {
		pin := obj(p)
		if pin["experiment_id"] == a.payload["experiment_id"] {
			if !same(pin, a.payload) {
				return reject("workflow_pin_mismatch")
			}
			return nil
		}
	}
	return pending("workflow_pin_missing")
}

func validateAssignment(c *catalog, e *event) error {
	p := e.payload
	d, err := c.get("iterations", str(p["experiment_id"]), integer(p["experiment_version"]))
	if err != nil {
		return err
	}
	e.iteration = d
	e.correlate(e)
	if obj(p["subject"])["unit"] != d["randomization_unit"] {
		return reject("randomization_unit_mismatch")
	}
	matched := false
	ids := map[string]bool{}
	total := int64(0)
	for _, raw := range d["variants"].([]any) {
		v := obj(raw)
		id := str(v["variant_id"])
		if ids[id] {
			return ErrReference
		}
		ids[id] = true
		total += integer(v["allocation_weight"])
		if v["variant_id"] == p["variant_id"] && same(v["pipeline"], p["pipeline"]) {
			matched = true
		}
	}
	if total != 10000 {
		return ErrReference
	}
	if !matched {
		return reject("assigned_treatment_mismatch")
	}
	if _, err = publishedPipeline(c, p["pipeline"]); err != nil {
		return err
	}
	snapshot, err := c.get("snapshots", str(p["config_snapshot_id"]), 0)
	if err != nil {
		return err
	}
	var snap xp.Snapshot
	if json.Unmarshal(wire(snapshot), &snap) != nil || xp.ValidateSnapshot(snap) != nil {
		return ErrReference
	}
	matched = false
	for _, raw := range snapshot["experiments"].([]any) {
		s := obj(raw)
		if s["experiment_id"] == p["experiment_id"] && integer(s["experiment_version"]) == integer(p["experiment_version"]) {
			if !snapshotAgrees(s, d) {
				return reject("snapshot_iteration_mismatch")
			}
			matched = true
		}
	}
	if !matched {
		return reject("snapshot_iteration_missing")
	}
	for _, r := range metricRefs(d) {
		m, err := c.get("metrics", str(obj(r)["metric_id"]), integer(obj(r)["metric_version"]))
		if err != nil {
			return err
		}
		if m["analysis_unit"] != d["randomization_unit"] {
			return ErrReference
		}
		if m["source"] == "outcome" && m["source_key"] != m["metric_id"] {
			return ErrReference
		}
		if m["source"] == "evaluation" {
			ref := obj(m["evaluator"])
			if m["source_key"] != ref["evaluator_id"] {
				return ErrReference
			}
			if _, err := c.get("evaluators", str(ref["evaluator_id"]), integer(ref["evaluator_version"])); err != nil {
				return err
			}
		}
	}
	return validateWorkflow(c, e, e)
}

func snapshotAgrees(snapshot, iteration document) bool {
	if snapshot["randomization_unit"] != iteration["randomization_unit"] {
		return false
	}
	a, b := obj(snapshot["eligibility"]), obj(iteration["eligibility"])
	if a["digest"] != b["digest"] || a["media_type"] != b["media_type"] {
		return false
	}
	variants := map[string]document{}
	for _, v := range snapshot["variants"].([]any) {
		d := obj(v)
		variants[str(d["variant_id"])] = d
	}
	for _, v := range iteration["variants"].([]any) {
		d := obj(v)
		other := variants[str(d["variant_id"])]
		if other == nil || !same(other["pipeline"], d["pipeline"]) || !same(other["allocation_weight"], d["allocation_weight"]) {
			return false
		}
	}
	return len(variants) == len(iteration["variants"].([]any))
}

func publishedPipeline(c *catalog, ref any) (document, error) {
	p := obj(ref)
	d, err := c.get("pipelines", str(p["pipeline_id"]), integer(p["pipeline_version"]))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, raw := range d["components"].([]any) {
		id := str(obj(raw)["component_id"])
		if seen[id] {
			return nil, ErrReference
		}
		seen[id] = true
	}
	return d, nil
}
func metricRefs(iteration document) []any {
	return append(append([]any{}, iteration["primary_metric"]), iteration["guardrail_metrics"].([]any)...)
}
func validValue(kind string, value any) bool {
	if kind == "binary" {
		_, ok := value.(bool)
		return ok
	}
	_, ok := value.(json.Number)
	return ok
}

func validateDependent(c *catalog, e *event, assignments map[string]*event) error {
	id := str(e.payload["assignment_id"])
	if e.fact.Kind == "evaluation" {
		id = str(obj(e.payload["target"])["assignment_id"])
	}
	e.fact.AssignmentID = id
	if id != "" {
		a := assignments[id]
		if a == nil {
			return pending("assignment_missing")
		}
		e.correlate(a)
		if a.fact.State == "pending" {
			return pending("assignment_pending")
		}
		if a.fact.State != "valid" {
			return reject("assignment_rejected")
		}
		if e.purpose() != a.purpose() {
			return reject("execution_purpose_mismatch")
		}
	}
	if err := validateWorkflow(c, e, e.assignment); err != nil {
		return err
	}
	switch e.fact.Kind {
	case "outcome":
		r := obj(e.payload["metric"])
		m, err := c.get("metrics", str(r["metric_id"]), integer(r["metric_version"]))
		if err != nil {
			return err
		}
		if m["source"] != "outcome" || m["source_key"] != m["metric_id"] || !validValue(str(m["kind"]), e.payload["value"]) {
			return reject("metric_value_mismatch")
		}
		if m["analysis_unit"] != obj(e.assignment.payload["subject"])["unit"] {
			return reject("metric_unit_mismatch")
		}
	case "evaluation":
		target := obj(e.payload["target"])
		if _, err := publishedPipeline(c, target["pipeline"]); err != nil {
			return err
		}
		r := obj(e.payload["evaluator"])
		d, err := c.get("evaluators", str(r["evaluator_id"]), integer(r["evaluator_version"]))
		if err != nil {
			return err
		}
		if e.payload["status"] == "completed" {
			b, err := c.artifact(d["output_schema"])
			if err != nil {
				return err
			}
			ok, err := validateScore(b, e.payload["score"])
			if err != nil {
				return err
			}
			if !ok {
				return reject("evaluator_score_mismatch")
			}
		}
	}
	return nil
}

// Decode uses the published schemas, including exact release dispatch and numeric
// types. Transport validation has already bounded payload size and expansion.
func decode(body []byte) (document, error) {
	return contracts.Validate(contracts.Semantic+"EventEnvelope", body)
}
