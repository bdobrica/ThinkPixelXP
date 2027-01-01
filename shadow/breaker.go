package shadow

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"time"

	"thinkpixelxp/breakers"
	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/localstore"
)

const (
	breakerServingSchema     = "urn:thinkpixel:xp:breakers-serving:1.0.0#/$defs/"
	breakerEligibilitySchema = "urn:thinkpixel:xp:protected-serving-eligibility:1.0.0"
)

type breakerConfig struct {
	PolicyFile      string                  `json:"policy_file"`
	SnapshotFile    string                  `json:"snapshot_file"`
	EligibilityFile string                  `json:"eligibility_file"`
	SubjectFile     string                  `json:"subject_file"`
	AssignmentPath  string                  `json:"assignment_path"`
	StorePath       string                  `json:"store_path"`
	MaxRecords      int                     `json:"max_records"`
	RuntimeActor    string                  `json:"runtime_actor_id"`
	OperatorActor   string                  `json:"operator_actor_id"`
	ResumeTokenFile string                  `json:"resume_token_file"`
	JetStream       *breakerJetStreamConfig `json:"jetstream"`
}

type protectedTurn struct {
	Version string `json:"schema_version"`
	Turn    turn   `json:"turn"`
}

type protectedExecution struct {
	ctx        context.Context
	cancel     context.CancelCauseFunc
	id         string
	assignment xp.Assignment
}

type breakerLane struct {
	engine        *breakers.Engine
	decisions     *xp.Client
	policy        breakers.Policy
	pipeline      xp.PipelineReference
	subject       xp.Subject
	runtimeKey    [32]byte
	runtimeActor  string
	operatorActor string
	slots         chan struct{}
	active        sync.Map
}

type breakerPrincipal struct {
	run            *protectedExecution
	operatorAction string
}

type breakerPrincipalKey struct{}

func readBreakerPolicy(cfg config) (breakers.Policy, string, int, error) {
	var policy breakers.Policy
	if cfg.Breaker == nil {
		return policy, "", 0, errors.New("breaker configuration required")
	}
	b := cfg.Breaker
	body, err := loadFile(b.PolicyFile, 64<<10)
	if err != nil || !decode(breakers.Schema+"Policy", body, &policy) ||
		policy.Scope != cfg.Scope || policy.Currency != "USD" || b.StorePath == "" {
		return policy, "", 0, errors.New("invalid scoped USD breaker policy or store path")
	}
	maxRecords := b.MaxRecords
	if maxRecords == 0 {
		maxRecords = 10000
	}
	return policy, objectstore.Digest(body), maxRecords, nil
}

// ProvisionBreaker creates the first authoritative store. Serving only opens it.
func ProvisionBreaker(path string) error {
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	policy, _, maxRecords, err := readBreakerPolicy(cfg)
	if err != nil {
		return err
	}
	store, err := breakers.Provision(cfg.Breaker.StorePath, policy, maxRecords)
	if err != nil {
		return err
	}
	return store.Close()
}

// A shared eligibility artifact lets different variant owners bind their own
// subjects to the same immutable experiment eligibility.
func readBreakerSubject(cfg *breakerConfig) (xp.Subject, string, error) {
	eligibility, err := loadFile(cfg.EligibilityFile, 64<<10)
	if err != nil {
		return xp.Subject{}, "", err
	}
	body := eligibility
	if cfg.SubjectFile != "" {
		body, err = loadFile(cfg.SubjectFile, 64<<10)
	}
	var subject xp.Subject
	if err != nil || !decode(contracts.Semantic+"Subject", body, &subject) || subject.Unit == "workflow_instance" {
		return xp.Subject{}, "", errors.New("invalid stateless breaker subject")
	}
	if cfg.SubjectFile != "" {
		var group struct {
			Subjects []xp.Subject `json:"subjects"`
		}
		if !decode(breakerEligibilitySchema, eligibility, &group) || !slices.Contains(group.Subjects, subject) {
			return xp.Subject{}, "", errors.New("breaker subject missing from published eligibility")
		}
	}
	return subject, objectstore.Digest(eligibility), nil
}

func openBreaker(cfg config, target runtime) (*breakerLane, func(), error) {
	policy, digest, maxRecords, err := readBreakerPolicy(cfg)
	if err != nil {
		return nil, nil, err
	}
	b := cfg.Breaker
	if !slices.Contains(target.guardrails, digest) {
		return nil, nil, errors.New("published pipeline must pin the breaker policy artifact")
	}
	if !cp.ValidID(b.RuntimeActor) || !cp.ValidID(b.OperatorActor) || b.RuntimeActor == b.OperatorActor || b.AssignmentPath == "" {
		return nil, nil, errors.New("breaker requires distinct runtime and operator principals and an assignment store")
	}
	snapshotBody, err := loadFile(b.SnapshotFile, 8<<20)
	if err != nil {
		return nil, nil, err
	}
	snapshot, err := xp.ParseSnapshot(snapshotBody)
	if err != nil || snapshot.Scope != cfg.Scope {
		return nil, nil, errors.New("invalid published breaker snapshot")
	}
	subject, eligibilityDigest, err := readBreakerSubject(b)
	if err != nil {
		return nil, nil, err
	}
	eligible := func(ref xp.ArtifactReference, candidate xp.Subject) (bool, error) {
		return ref.Digest == eligibilityDigest && ref.MediaType == "application/json" && candidate == subject, nil
	}
	matching := false
	for _, experiment := range snapshot.Experiments {
		if experiment.ExperimentID != policy.ExperimentID || experiment.ExperimentVersion != policy.ExperimentVersion {
			continue
		}
		approved, _ := eligible(experiment.Eligibility, subject)
		for _, variant := range experiment.Variants {
			if approved && experiment.RandomizationUnit == subject.Unit && variant.VariantID == policy.VariantID && variant.Pipeline == target.pipeline {
				matching = true
			}
		}
	}
	if !matching {
		return nil, nil, errors.New("published snapshot does not match the protected variant and subject artifact")
	}

	store, err := breakers.Open(b.StorePath, policy, maxRecords)
	if err != nil {
		return nil, nil, err
	}
	assignments, err := localstore.Open(b.AssignmentPath)
	if err != nil {
		store.Close()
		return nil, nil, err
	}
	closeStores := func() {
		assignments.Close()
		store.Close()
	}
	lane := &breakerLane{
		policy: policy, pipeline: target.pipeline, subject: subject,
		runtimeKey: key(target.token), runtimeActor: b.RuntimeActor, operatorActor: b.OperatorActor,
		slots: make(chan struct{}, cfg.MaxInFlight),
	}
	lane.decisions, err = xp.NewClient(cfg.Scope, eligible, xp.Options{Store: assignments})
	if err != nil || !lane.decisions.Refresh(snapshot) {
		closeStores()
		return nil, nil, errors.New("breaker snapshot rejected by assignment SDK")
	}
	lane.engine, err = breakers.New(store, policy, lane, time.Now)
	if err != nil {
		closeStores()
		return nil, nil, err
	}
	return lane, closeStores, nil
}

func (b *breakerLane) matches(a xp.Assignment) bool {
	return a.ExperimentID == b.policy.ExperimentID && a.ExperimentVersion == b.policy.ExperimentVersion &&
		a.VariantID == b.policy.VariantID && a.Pipeline == b.pipeline && a.Subject == b.subject
}

func (b *breakerLane) Authorize(ctx context.Context, policy breakers.Policy, action string, req breakers.Request) (string, error) {
	principal, _ := ctx.Value(breakerPrincipalKey{}).(breakerPrincipal)
	if policy == b.policy && ctx.Err() == nil {
		if (action == "audit" || action == "resume") && principal.operatorAction == action {
			return b.operatorActor, nil
		}
		if run := principal.run; action == "reserve" && run != nil && run.ctx.Err() == nil &&
			run.id == req.ExecutionID && run.assignment.AssignmentID == req.AssignmentID && b.matches(run.assignment) {
			return b.runtimeActor, nil
		}
	}
	return "", breakers.ErrDenied
}

func (b *breakerLane) begin(ctx context.Context, id string) (*protectedExecution, bool) {
	select {
	case b.slots <- struct{}{}:
	default:
		return nil, false
	}
	result, err := b.decisions.Decide(b.policy.ExperimentID, b.subject, "production", "")
	if err != nil || result.Assignment == nil || !b.matches(*result.Assignment) {
		<-b.slots
		return nil, false
	}
	ctx, cancel := context.WithCancelCause(ctx)
	run := &protectedExecution{ctx: ctx, cancel: cancel, id: id, assignment: *result.Assignment}
	b.active.Store(id, run)
	return run, true
}

func (b *breakerLane) end(run *protectedExecution) {
	run.cancel(nil)
	b.active.Delete(run.id)
	<-b.slots
}

func (b *breakerLane) reserve(run *protectedExecution, request string, usage breakers.Usage) error {
	ctx := context.WithValue(run.ctx, breakerPrincipalKey{}, breakerPrincipal{run: run})
	err := b.engine.Reserve(ctx, breakers.Request{
		RequestID: request, ExecutionID: run.id, AssignmentID: run.assignment.AssignmentID, Usage: usage,
	})
	if err != nil {
		run.cancel(breakers.ErrDenied)
	}
	return err
}

func (b *breakerLane) reserveStep(w http.ResponseWriter, r *http.Request) {
	if !authorized(r, b.runtimeKey) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var step struct {
		Execution string         `json:"execution_id"`
		ID        string         `json:"step_id"`
		Usage     breakers.Usage `json:"usage"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil || !jsonContent(r.Header) || !decode(breakerServingSchema+"Reservation", raw, &step) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	value, ok := b.active.Load(step.Execution)
	if !ok {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	run := value.(*protectedExecution)
	request := fmt.Sprintf("%s.step.%x", run.id, sha256.Sum256([]byte(step.ID)))
	if b.reserve(run, request, step.Usage) != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *breakerLane) audit(w http.ResponseWriter, r *http.Request) {
	ctx := context.WithValue(r.Context(), breakerPrincipalKey{}, breakerPrincipal{operatorAction: "audit"})
	events, err := b.engine.Audit(ctx)
	if err != nil {
		http.Error(w, "breaker audit unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(events)
}

func (b *breakerLane) status(w http.ResponseWriter, r *http.Request) {
	ctx := context.WithValue(r.Context(), breakerPrincipalKey{}, breakerPrincipal{operatorAction: "audit"})
	paused, trip, err := b.engine.Status(ctx)
	if err != nil {
		http.Error(w, "breaker status unavailable", http.StatusServiceUnavailable)
		return
	}
	status := struct {
		Version           string          `json:"schema_version"`
		Scope             xp.Scope        `json:"scope"`
		ExperimentID      string          `json:"experiment_id"`
		ExperimentVersion int64           `json:"experiment_version"`
		VariantID         string          `json:"variant_id"`
		Paused            bool            `json:"paused"`
		LatestTrip        *breakers.Event `json:"latest_trip"`
	}{
		Version: "1.0.0", Scope: b.policy.Scope, ExperimentID: b.policy.ExperimentID,
		ExperimentVersion: b.policy.ExperimentVersion, VariantID: b.policy.VariantID,
		Paused: paused, LatestTrip: trip,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(status)
}

func (b *breakerLane) resume(w http.ResponseWriter, r *http.Request) {
	var request struct {
		TripID string `json:"trip_id"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil || !jsonContent(r.Header) || !decode(breakerServingSchema+"Resume", raw, &request) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	ctx := context.WithValue(r.Context(), breakerPrincipalKey{}, breakerPrincipal{operatorAction: "resume"})
	err = b.engine.Resume(ctx, request.TripID)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, breakers.ErrConflict):
		http.Error(w, "trip is not current or audit delivery is pending", http.StatusConflict)
	default:
		http.Error(w, "breaker resume unavailable", http.StatusServiceUnavailable)
	}
}

// Abort repeats the owner-side cancellation before publication. If the run
// already ended or the owner restarted, there is no local turn left to cancel.
func (b *breakerLane) Abort(_ context.Context, event breakers.Event) error {
	if event.Scope != b.policy.Scope || event.Action != "trip" {
		return breakers.ErrInvalid
	}
	if value, ok := b.active.Load(event.ExecutionID); ok {
		value.(*protectedExecution).cancel(breakers.ErrDenied)
	}
	return nil
}
