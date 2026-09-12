package ledger

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"sort"
	"strconv"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
)

type document = map[string]any

func obj(v any) document  { d, _ := v.(map[string]any); return d }
func str(v any) string    { s, _ := v.(string); return s }
func integer(v any) int64 { n, _ := v.(json.Number); i, _ := n.Int64(); return i }
func wire(v any) []byte   { b, _ := json.Marshal(v); return b }
func same(a, b any) bool {
	x, y := wire(a), wire(b)
	if bytes.Equal(x, y) {
		return true
	}
	var left, right any
	d := json.NewDecoder(bytes.NewReader(x))
	d.UseNumber()
	if d.Decode(&left) != nil {
		return false
	}
	d = json.NewDecoder(bytes.NewReader(y))
	d.UseNumber()
	if d.Decode(&right) != nil {
		return false
	}
	return equalValue(left, right)
}
func equalValue(a, b any) bool {
	switch x := a.(type) {
	case document:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			other, ok := y[k]
			if !ok || !equalValue(v, other) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i, v := range x {
			if !equalValue(v, y[i]) {
				return false
			}
		}
		return true
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		r, ok := new(big.Rat).SetString(string(x))
		if !ok {
			return false
		}
		s, ok := new(big.Rat).SetString(string(y))
		return ok && r.Cmp(s) == 0
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	default:
		return a == nil && b == nil
	}
}
func refKey(kind, id string, version int64) string {
	return string(xp.EncodeFields(kind, id, strconv.FormatInt(version, 10)))
}

type catalog struct {
	ctx       context.Context
	scope     xp.Scope
	registry  Registry
	artifacts Artifacts
	retained  map[string]Reference
	docs      map[string]document
}

var specifications = map[string][3]string{
	"iterations": {"ExperimentVersion", "experiment_id", "experiment_version"},
	"pipelines":  {"PipelineManifest", "pipeline_id", "pipeline_version"},
	"metrics":    {"MetricDefinition", "metric_id", "metric_version"},
	"evaluators": {"EvaluatorDefinition", "evaluator_id", "evaluator_version"},
	"workflows":  {"WorkflowInstance", "workflow_instance_id", ""},
	"snapshots":  {"", "snapshot_id", ""},
}

func (c *catalog) get(kind, id string, version int64) (document, error) {
	key := refKey(kind, id, version)
	if d, ok := c.docs[key]; ok {
		return d, nil
	}
	old, exists := c.retained[key]
	body := old.Body
	if !exists || kind == "workflows" {
		if c.registry == nil {
			return nil, ErrMissing
		}
		fresh, err := c.registry.Get(c.ctx, c.scope, kind, id, version)
		if err != nil {
			if exists && errors.Is(err, ErrMissing) {
				fresh = body
			} else {
				return nil, err
			}
		}
		body = fresh
	}
	spec, ok := specifications[kind]
	if !ok || len(body) > 1<<20 {
		return nil, ErrReference
	}
	schema := contracts.Semantic + spec[0]
	if kind == "snapshots" {
		schema = "urn:thinkpixel:xp:assignment-snapshot:1.0.0"
	}
	d, err := contracts.Validate(schema, body)
	if err != nil || str(d[spec[1]]) != id || !same(d["scope"], c.scope) || spec[2] != "" && integer(d[spec[2]]) != version {
		return nil, ErrReference
	}
	if kind == "workflows" {
		pins := map[string]any{}
		for _, p := range d["pinned_assignments"].([]any) {
			a := obj(p)
			experiment := str(a["experiment_id"])
			if _, ok := pins[experiment]; ok {
				return nil, ErrReference
			}
			pins[experiment] = a
		}
		if exists {
			prior, err := contracts.Validate(contracts.Semantic+"WorkflowInstance", old.Body)
			if err != nil || !same(prior["created_at"], d["created_at"]) {
				return nil, ErrReference
			}
			for _, p := range prior["pinned_assignments"].([]any) {
				if !same(p, pins[str(obj(p)["experiment_id"])]) {
					return nil, ErrReference
				}
			}
		}
	}
	c.retained[key] = Reference{kind, id, version, append([]byte(nil), body...)}
	c.docs[key] = d
	return d, nil
}

func (c *catalog) artifact(ref any) ([]byte, error) {
	var a xp.ArtifactReference
	if json.Unmarshal(wire(ref), &a) != nil {
		return nil, ErrReference
	}
	key := refKey("artifacts", a.Digest, 0)
	r, exists := c.retained[key]
	body := r.Body
	if !exists {
		if c.artifacts == nil {
			return nil, ErrMissing
		}
		var err error
		body, err = c.artifacts.Read(c.ctx, c.scope, a)
		if err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(body)
	if len(body) > 1<<20 || "sha256:"+hex.EncodeToString(sum[:]) != a.Digest {
		return nil, ErrReference
	}
	c.retained[key] = Reference{"artifacts", a.Digest, 0, append([]byte(nil), body...)}
	return body, nil
}

func (c *catalog) list() []Reference {
	keys := make([]string, 0, len(c.retained))
	for k := range c.retained {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Reference, 0, len(keys))
	for _, k := range keys {
		out = append(out, c.retained[k])
	}
	return out
}

type offlineLoader struct{}

func (offlineLoader) Load(string) (any, error) { return nil, ErrReference }
func validateScore(schema []byte, value any) (bool, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema))
	if err != nil {
		return false, ErrReference
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	c.UseLoader(offlineLoader{})
	const uri = "urn:thinkpixel:xp:ledger:evaluator-output"
	if c.AddResource(uri, doc) != nil {
		return false, ErrReference
	}
	s, err := c.Compile(uri)
	if err != nil {
		return false, ErrReference
	}
	return s.Validate(value) == nil, nil
}
