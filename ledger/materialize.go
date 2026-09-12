package ledger

import (
	"encoding/json"
	"errors"
	"math/big"
	"sort"
	"thinkpixelxp/contracts"
)

func matches(e *event, m document) bool {
	switch str(m["source"]) {
	case "outcome":
		return e.fact.Kind == "outcome" && same(e.payload["metric"], document{"metric_id": m["metric_id"], "metric_version": m["metric_version"]})
	case "feedback":
		return e.fact.Kind == "feedback" && e.payload["dimension"] == m["source_key"]
	case "evaluation":
		return e.fact.Kind == "evaluation" && same(e.payload["evaluator"], m["evaluator"])
	}
	return false
}

func mapping(c *catalog, m document) (document, error) {
	if m["source"] == "outcome" {
		return nil, nil
	}
	b, err := c.artifact(m["source_configuration"])
	if err != nil {
		return nil, err
	}
	d, err := contracts.Validate("urn:thinkpixel:xp:source-mapping:1.0.0", b)
	if err != nil {
		return nil, pending("source_mapping_unsupported")
	}
	if d["operation"] == "identity" {
		if d["input_kind"] == "boolean" && m["kind"] != "binary" || d["input_kind"] == "number" && m["kind"] != "continuous" {
			return nil, reject("source_mapping_type_mismatch")
		}
	} else {
		if m["kind"] != "binary" || !inputType(str(d["input_kind"]), d["equals"]) {
			return nil, reject("source_mapping_type_mismatch")
		}
	}
	return d, nil
}
func inputType(kind string, v any) bool {
	if kind == "boolean" {
		_, ok := v.(bool)
		return ok
	}
	_, ok := v.(json.Number)
	return ok
}
func convert(d document, v any) (any, error) {
	if d == nil {
		return v, nil
	}
	if !inputType(str(d["input_kind"]), v) {
		return nil, reject("source_value_type_mismatch")
	}
	if d["operation"] == "identity" {
		return v, nil
	}
	if b, ok := v.(bool); ok {
		return b == d["equals"], nil
	}
	a, _ := new(big.Rat).SetString(string(v.(json.Number)))
	b, _ := new(big.Rat).SetString(string(d["equals"].(json.Number)))
	return a.Cmp(b) == 0, nil
}

func measure(c *catalog, a *event, m document, events []*event) (Measurement, error) {
	out := Measurement{MetricID: str(m["metric_id"]), MetricVersion: integer(m["metric_version"]), State: "missing", EventIDs: []string{}}
	d, err := mapping(c, m)
	if err != nil {
		var i issue
		if errors.Is(err, ErrMissing) || errors.As(err, &i) {
			out.State = "pending"
			if i.state == "rejected" {
				out.State = "invalid"
			}
			return out, nil
		}
		return out, err
	}
	start := epoch(str(a.payload["assigned_at"]))
	duration, ok := new(big.Rat).SetString(strNumber(m["window_seconds"]))
	if !ok {
		return out, ErrReference
	}
	end := new(big.Rat).Add(start, duration)
	selected := []*event{}
	blocked := ""
	for _, e := range events {
		if !matches(e, m) {
			continue
		}
		occurred := epoch(str(e.doc["occurred_at"]))
		if occurred == nil || occurred.Cmp(start) < 0 || occurred.Cmp(end) >= 0 {
			continue
		}
		if e.fact.State == "pending" {
			if blocked == "" {
				blocked = "pending"
			}
			continue
		}
		if e.fact.State != "valid" {
			blocked = "invalid"
			continue
		}
		if e.fact.Kind == "evaluation" && e.payload["status"] != "completed" {
			continue
		}
		selected = append(selected, e)
	}
	if blocked != "" {
		out.State = blocked
		return out, nil
	}
	sort.Slice(selected, func(i, j int) bool {
		cmp := epoch(str(selected[i].doc["occurred_at"])).Cmp(epoch(str(selected[j].doc["occurred_at"])))
		if cmp == 0 {
			return selected[i].fact.EventID < selected[j].fact.EventID
		}
		return cmp < 0
	})
	values := []any{}
	seenEvaluations := map[string]bool{}
	for _, e := range selected {
		value := e.payload["value"]
		if e.fact.Kind == "evaluation" {
			id := str(e.payload["evaluation_id"])
			if seenEvaluations[id] {
				continue
			}
			seenEvaluations[id] = true
			value = e.payload["score"]
		}
		v, err := convert(d, value)
		if err != nil || !validValue(str(m["kind"]), v) {
			out.State = "invalid"
			out.EventIDs = []string{}
			return out, nil
		}
		values = append(values, v)
		out.EventIDs = append(out.EventIDs, e.fact.EventID)
	}
	if len(values) == 0 {
		if m["missing_value_policy"] == "zero" {
			out.State = "zero"
			if m["kind"] == "binary" {
				b := false
				out.Boolean = &b
			} else {
				out.Number = &Rational{"0", "1"}
			}
		}
		return out, nil
	}
	out.State = "observed"
	if m["kind"] == "binary" {
		b := false
		if m["aggregation"] == "last" {
			b = values[len(values)-1].(bool)
		} else {
			for _, v := range values {
				b = b || v.(bool)
			}
		}
		out.Boolean = &b
	} else {
		r := new(big.Rat)
		if m["aggregation"] == "last" {
			r.SetString(string(values[len(values)-1].(json.Number)))
		} else {
			for _, v := range values {
				n, _ := new(big.Rat).SetString(string(v.(json.Number)))
				r.Add(r, n)
			}
			if m["aggregation"] == "mean" {
				r.Quo(r, new(big.Rat).SetInt64(int64(len(values))))
			}
		}
		out.Number = &Rational{r.Num().String(), r.Denom().String()}
	}
	return out, nil
}
func strNumber(v any) string { n, _ := v.(json.Number); return string(n) }

func makeUnit(c *catalog, a *event, events []*event) (Unit, error) {
	u := Unit{ExperimentID: a.fact.ExperimentID, ExperimentVersion: a.fact.ExperimentVersion, Subject: *a.fact.Subject, AssignmentID: a.fact.AssignmentID, VariantID: a.fact.VariantID, AssignedAt: str(a.payload["assigned_at"]), Weight: 1, ExposureIDs: []string{}, DeviationIDs: []string{}, Measurements: []Measurement{}}
	for _, e := range events {
		if e.fact.State == "valid" && e.fact.Kind == "exposure" {
			u.ExposureIDs = append(u.ExposureIDs, e.fact.EventID)
			if len(obj(e.payload["realized_treatment"])["protocol_deviations"].([]any)) > 0 {
				u.DeviationIDs = append(u.DeviationIDs, e.fact.EventID)
			}
		}
	}
	seen := map[string]bool{}
	for _, r := range metricRefs(a.iteration) {
		ref := obj(r)
		key := refKey("metrics", str(ref["metric_id"]), integer(ref["metric_version"]))
		if seen[key] {
			continue
		}
		seen[key] = true
		m, err := c.get("metrics", str(ref["metric_id"]), integer(ref["metric_version"]))
		if err != nil {
			return u, err
		}
		value, err := measure(c, a, m, events)
		if err != nil {
			return u, err
		}
		u.Measurements = append(u.Measurements, value)
	}
	return u, nil
}
