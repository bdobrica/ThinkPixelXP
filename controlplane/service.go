// Package controlplane owns publication semantics behind storage and artifact ports.
package controlplane

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

var (
	ErrInvalid  = errors.New("invalid request")
	ErrConflict = errors.New("immutable version conflict")
	ErrNotFound = errors.New("not found")
	ErrArtifact = errors.New("artifact verification failed")
)

type Kind string

const (
	Experiments Kind = "experiments"
	Pipelines   Kind = "pipelines"
	Iterations  Kind = "iterations"
	Metrics     Kind = "metrics"
	Evaluators  Kind = "evaluators"
	Datasets    Kind = "datasets"
)

type kindSpec struct{ schema, id, version string }

var kinds = map[Kind]kindSpec{
	Experiments: {contracts.Semantic + "Experiment", "experiment_id", ""},
	Pipelines:   {contracts.Semantic + "PipelineManifest", "pipeline_id", "pipeline_version"},
	Iterations:  {contracts.Semantic + "ExperimentVersion", "experiment_id", "experiment_version"},
	Metrics:     {contracts.Semantic + "MetricDefinition", "metric_id", "metric_version"},
	Evaluators:  {contracts.Semantic + "EvaluatorDefinition", "evaluator_id", "evaluator_version"},
	Datasets:    {contracts.Control + "DatasetMetadata", "dataset_id", "dataset_version"},
}

type Operational struct {
	ExperimentID string `json:"experiment_id"`
	Version      int64  `json:"experiment_version"`
	State        string `json:"state"`
	Traffic      int64  `json:"traffic_basis_points"`
}

// ExperimentSummary identifies a published experiment and its iteration history.
type ExperimentSummary struct {
	ExperimentID      string  `json:"experiment_id"`
	Name              string  `json:"name"`
	CurrentVersion    int64   `json:"current_version,omitempty"`
	PublishedVersions []int64 `json:"published_versions"`
}

type Audit struct {
	AuditID    string       `json:"audit_id"`
	ActorID    string       `json:"actor_id"`
	Action     string       `json:"action"`
	EntityID   string       `json:"entity_id"`
	Version    int64        `json:"version"`
	OccurredAt string       `json:"occurred_at"`
	Before     *Operational `json:"before,omitempty"`
	After      *Operational `json:"after,omitempty"`
}
type Tx interface {
	Get(Kind, string, int64) ([]byte, error)
	LatestVersion(Kind, string) (int64, error)
	Insert(Kind, string, int64, []byte) error
	ListExperiments() ([]ExperimentSummary, error)
	Operations() ([]Operational, error)
	PutOperation(Operational) error
	Snapshot(string) ([]byte, error) // empty ID selects latest
	SaveSnapshot(xp.Snapshot, []byte) error
	AppendAudit(Audit) error
	Audits(experimentID string, version int64) ([]Audit, error) // empty experiment ID reads the scope
	InsertServingLatency(ServingLatencyReceipt, []byte) error
	ServingLatency(string, int64) ([]ServingLatencyArm, error)
	ServingExecutions(id string, version int64, variant, outcome, after string, limit int) ([]ServingExecution, error)
}
type Repository interface {
	CreateScope(context.Context, xp.Scope, Audit) error
	WithScope(context.Context, xp.Scope, bool, func(Tx) error) error
}
type ArtifactResolver interface {
	Open(context.Context, xp.Scope, xp.ArtifactReference) (io.ReadCloser, error)
}
type Service struct {
	Repository Repository
	Artifacts  ArtifactResolver
}

func integer(value any) int64 {
	switch n := value.(type) {
	case json.Number:
		v, _ := n.Int64()
		return v
	case float64:
		return int64(n)
	}
	return 0
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("random source unavailable")
	}
	return hex.EncodeToString(b[:])
}
func audit(actor, action, id string, version int64) Audit {
	return Audit{AuditID: newID(), ActorID: actor, Action: action, EntityID: id, Version: version, OccurredAt: time.Now().UTC().Format(time.RFC3339Nano)}
}
func (s *Service) CreateScope(ctx context.Context, scope xp.Scope, actor string) error {
	if !ValidScope(scope) || !ValidID(actor) {
		return ErrInvalid
	}
	return s.Repository.CreateScope(ctx, scope, audit(actor, "scope.create", scope.EnvironmentID, 0))
}
func (s *Service) Publish(ctx context.Context, scope xp.Scope, kind Kind, body []byte, actor string) error {
	spec, ok := kinds[kind]
	if !ok || !ValidScope(scope) || !ValidID(actor) {
		return ErrInvalid
	}
	doc, err := contracts.Validate(spec.schema, body)
	if err != nil {
		return ErrInvalid
	}
	var docScope xp.Scope
	b, _ := json.Marshal(doc["scope"])
	_ = json.Unmarshal(b, &docScope)
	if docScope != scope {
		return ErrInvalid
	}
	id := doc[spec.id].(string)
	if !ValidID(id) {
		return ErrInvalid
	}
	version := int64(0)
	if spec.version != "" {
		version = integer(doc[spec.version])
	}
	canonical, err := json.Marshal(doc)
	if err != nil {
		return ErrInvalid
	}
	// An already-published identical document is a no-op, even if its artifact
	// backend is temporarily unavailable. Recheck under the write lock below.
	exists := false
	err = s.Repository.WithScope(ctx, scope, false, func(tx Tx) error {
		old, e := tx.Get(kind, id, version)
		if errors.Is(e, ErrNotFound) {
			return nil
		}
		if e != nil {
			return e
		}
		previous, e := contracts.Validate(spec.schema, old)
		if e != nil {
			return ErrInvalid
		}
		prior, _ := json.Marshal(previous)
		if string(prior) != string(canonical) {
			return ErrConflict
		}
		exists = true
		return nil
	})
	if err != nil || exists {
		return err
	}
	// Hash verification happens before taking the environment's write lock.
	if err = s.verifyArtifacts(ctx, scope, doc); err != nil {
		return err
	}
	return s.Repository.WithScope(ctx, scope, true, func(tx Tx) error {
		old, err := tx.Get(kind, id, version)
		if err == nil {
			previous, e := contracts.Validate(spec.schema, old)
			if e != nil {
				return ErrInvalid
			}
			prior, _ := json.Marshal(previous)
			if string(prior) == string(canonical) {
				return nil
			}
			return ErrConflict
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		latest, err := tx.LatestVersion(kind, id)
		if err != nil {
			return err
		}
		if version > 0 && version <= latest {
			return ErrConflict
		}
		if err = validateReferences(tx, scope, kind, doc); err != nil {
			return err
		}
		if err = tx.Insert(kind, id, version, canonical); err != nil {
			return err
		}
		if kind == Iterations {
			if err = tx.PutOperation(Operational{id, version, "paused", 0}); err != nil {
				return err
			}
			if err = publishSnapshot(tx, scope); err != nil {
				return err
			}
		}
		return tx.AppendAudit(audit(actor, string(kind)+".publish", id, version))
	})
}
func validateReferences(tx Tx, scope xp.Scope, kind Kind, d map[string]any) error {
	get := func(k Kind, ref any, id, ver string) (map[string]any, error) {
		r := ref.(map[string]any)
		b, err := tx.Get(k, r[id].(string), integer(r[ver]))
		if err != nil {
			return nil, err
		}
		var doc map[string]any
		if json.Unmarshal(b, &doc) != nil {
			return nil, ErrInvalid
		}
		return doc, nil
	}
	switch kind {
	case Pipelines:
		seen := map[string]bool{}
		for _, raw := range d["components"].([]any) {
			c := raw.(map[string]any)
			id := c["component_id"].(string)
			if !ValidID(id) || seen[id] {
				return ErrInvalid
			}
			seen[id] = true
		}
	case Metrics:
		if !ValidID(d["source_key"].(string)) {
			return ErrInvalid
		}
		if d["source"] == "outcome" && d["source_key"] != d["metric_id"] {
			return ErrInvalid
		}
		if d["source"] == "evaluation" {
			ref := d["evaluator"].(map[string]any)
			if d["source_key"] != ref["evaluator_id"] {
				return ErrInvalid
			}
			if _, err := get(Evaluators, ref, "evaluator_id", "evaluator_version"); err != nil {
				return err
			}
		}
	case Iterations:
		if _, err := tx.Get(Experiments, d["experiment_id"].(string), 0); err != nil {
			return err
		}
		var e xp.Experiment
		encoded, _ := json.Marshal(d)
		_ = json.Unmarshal(encoded, &e)
		// Integer-valued JSON numbers are normalized when decoding the map above.
		e.ExperimentVersion = integer(d["experiment_version"])
		e.State = "paused"
		e.TrafficBasisPoints = 0
		projection := xp.Snapshot{SchemaVersion: "1.0.0", Algorithm: "xp-sha256-v1", Scope: scope, SnapshotID: "validation", Revision: 1, Experiments: []xp.Experiment{e}}
		if xp.ValidateSnapshot(projection) != nil {
			return ErrInvalid
		}
		for _, v := range d["variants"].([]any) {
			if _, err := get(Pipelines, v.(map[string]any)["pipeline"], "pipeline_id", "pipeline_version"); err != nil {
				return err
			}
		}
		refs := append([]any{d["primary_metric"]}, d["guardrail_metrics"].([]any)...)
		for _, ref := range refs {
			metric, err := get(Metrics, ref, "metric_id", "metric_version")
			if err != nil {
				return err
			}
			if metric["analysis_unit"] != d["randomization_unit"] {
				return ErrInvalid
			}
		}
	}
	return nil
}
func (s *Service) verifyArtifacts(ctx context.Context, scope xp.Scope, value any) error {
	switch v := value.(type) {
	case map[string]any:
		if digest, ok := v["digest"].(string); ok {
			if _, ok := v["media_type"]; !ok || s.Artifacts == nil {
				return ErrArtifact
			}
			var ref xp.ArtifactReference
			b, _ := json.Marshal(v)
			if json.Unmarshal(b, &ref) != nil {
				return ErrArtifact
			}
			r, err := s.Artifacts.Open(ctx, scope, ref)
			if err != nil {
				return ErrArtifact
			}
			h := sha256.New()
			n, err := io.Copy(h, io.LimitReader(r, 16*1024*1024+1))
			closeErr := r.Close()
			if err != nil || closeErr != nil || n > 16*1024*1024 || "sha256:"+hex.EncodeToString(h.Sum(nil)) != digest {
				return ErrArtifact
			}
			return nil
		}
		for _, child := range v {
			if err := s.verifyArtifacts(ctx, scope, child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range v {
			if err := s.verifyArtifacts(ctx, scope, child); err != nil {
				return err
			}
		}
	}
	return nil
}
func publishSnapshot(tx Tx, scope xp.Scope) error {
	revision := int64(1)
	previous, err := tx.Snapshot("")
	if err == nil {
		var old xp.Snapshot
		if json.Unmarshal(previous, &old) != nil {
			return ErrInvalid
		}
		revision = old.Revision + 1
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	ops, err := tx.Operations()
	if err != nil {
		return err
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].ExperimentID < ops[j].ExperimentID })
	snapshot := xp.Snapshot{SchemaVersion: "1.0.0", Algorithm: "xp-sha256-v1", Scope: scope, SnapshotID: newID(), Revision: revision, Experiments: []xp.Experiment{}}
	for _, op := range ops {
		body, err := tx.Get(Iterations, op.ExperimentID, op.Version)
		if err != nil {
			return err
		}
		var e xp.Experiment
		if json.Unmarshal(body, &e) != nil {
			return ErrInvalid
		}
		e.State = op.State
		e.TrafficBasisPoints = op.Traffic
		snapshot.Experiments = append(snapshot.Experiments, e)
	}
	if xp.ValidateSnapshot(snapshot) != nil {
		return ErrInvalid
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return tx.SaveSnapshot(snapshot, data)
}
func (s *Service) SetOperational(ctx context.Context, scope xp.Scope, id string, body []byte, actor string) error {
	if !ValidScope(scope) || !ValidID(id) || !ValidID(actor) {
		return ErrInvalid
	}
	doc, err := contracts.Validate(contracts.Control+"OperationalChange", body)
	if err != nil {
		return ErrInvalid
	}
	return s.Repository.WithScope(ctx, scope, true, func(tx Tx) error {
		ops, err := tx.Operations()
		if err != nil {
			return err
		}
		for _, old := range ops {
			if old.ExperimentID == id {
				if old.Version != integer(doc["experiment_version"]) {
					return ErrConflict
				}
				next := old
				next.State = doc["state"].(string)
				next.Traffic = integer(doc["traffic_basis_points"])
				if next == old {
					return nil
				}
				if err = tx.PutOperation(next); err != nil {
					return err
				}
				if err = publishSnapshot(tx, scope); err != nil {
					return err
				}
				action := "experiment.ramp"
				if next.State != old.State {
					if next.State == "paused" {
						action = "experiment.pause"
					} else {
						action = "experiment.resume"
					}
				}
				a := audit(actor, action, id, old.Version)
				a.Before = &old
				a.After = &next
				return tx.AppendAudit(a)
			}
		}
		return ErrNotFound
	})
}
func (s *Service) Snapshot(ctx context.Context, scope xp.Scope, id string) (out []byte, err error) {
	err = s.Repository.WithScope(ctx, scope, false, func(tx Tx) error { var e error; out, e = tx.Snapshot(id); return e })
	return
}
func (s *Service) Get(ctx context.Context, scope xp.Scope, kind Kind, id string, version int64) (out []byte, err error) {
	if _, ok := kinds[kind]; !ok || !ValidID(id) {
		return nil, ErrInvalid
	}
	err = s.Repository.WithScope(ctx, scope, false, func(tx Tx) error { var e error; out, e = tx.Get(kind, id, version); return e })
	return
}
func (s *Service) ListExperiments(ctx context.Context, scope xp.Scope) (out []ExperimentSummary, err error) {
	err = s.Repository.WithScope(ctx, scope, false, func(tx Tx) error {
		out, err = tx.ListExperiments()
		return err
	})
	return
}

func (s *Service) Audits(ctx context.Context, scope xp.Scope) ([]Audit, error) {
	return s.audits(ctx, scope, "", 0)
}

func (s *Service) audits(ctx context.Context, scope xp.Scope, experimentID string, version int64) (out []Audit, err error) {
	err = s.Repository.WithScope(ctx, scope, false, func(tx Tx) error {
		if experimentID != "" {
			if _, err := tx.Get(Iterations, experimentID, version); err != nil {
				return err
			}
		}
		records, err := tx.Audits(experimentID, version)
		out = records
		return err
	})
	return
}
