// Package thinkpixel adapts XP offline trials to governed ThinkPixel Runs.
package thinkpixel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"time"

	bolt "go.etcd.io/bbolt"
	"go.opentelemetry.io/otel/attribute"

	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/offline"
	"thinkpixelxp/offline/replay"
	xp "thinkpixelxp/sdk/go/assignment"
)

const maxFixture = 64 << 10

var runtimeID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var digest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

type Binding struct {
	Pipeline              xp.PipelineReference `json:"pipeline"`
	ArtifactDigest        string               `json:"runtime_artifact_digest"`
	ManifestDigest        string               `json:"manifest_digest"`
	AgentID               string               `json:"agent_id"`
	VersionDigest         string               `json:"agent_version_digest"`
	RuntimeSpec           string               `json:"runtime_spec_id"`
	Profile               string               `json:"runtime_profile_id"`
	SourceReference       string               `json:"source_reference"`
	InitialDigest         string               `json:"initial_state_digest"`
	ToolCalls             uint64               `json:"tool_calls,omitempty"`
	ReplayRecordingDigest string               `json:"replay_recording_digest,omitempty"`
	Runtime               *Service             `json:"-"`
}

type Adapter struct {
	scope         xp.Scope
	credential    [32]byte
	bindings      map[xp.PipelineReference]Binding
	governance    *Service
	registry      offline.Registry
	db            *bolt.DB
	poll, cleanup time.Duration
}

type Options struct {
	Scope                        xp.Scope
	Token                        string
	Bindings                     []Binding
	Governance                   *Service
	Registry                     offline.Registry
	DB                           *bolt.DB
	PollInterval, CleanupTimeout time.Duration
}

func New(o Options) (*Adapter, error) {
	if !cp.ValidScope(o.Scope) || !validToken(o.Token) || o.Governance == nil || o.Registry == nil ||
		o.DB == nil || o.PollInterval <= 0 || o.CleanupTimeout <= 0 || len(o.Bindings) == 0 {
		return nil, errors.New("invalid ThinkPixel adapter configuration")
	}
	bindings := make(map[xp.PipelineReference]Binding, len(o.Bindings))
	for _, binding := range o.Bindings {
		p := binding.Pipeline
		if _, exists := bindings[p]; exists || !cp.ValidID(p.PipelineID) || p.PipelineVersion <= 0 ||
			!digest.MatchString(binding.ManifestDigest) || !digest.MatchString(binding.ArtifactDigest) || !runtimeID.MatchString(binding.AgentID) ||
			!digest.MatchString(binding.VersionDigest) || !cp.ValidID(binding.RuntimeSpec) || !cp.ValidID(binding.Profile) ||
			binding.SourceReference == "" || len(binding.SourceReference) > 128 ||
			!digest.MatchString(binding.InitialDigest) || binding.ToolCalls > 1 || binding.Runtime == nil ||
			(binding.ReplayRecordingDigest != "" && (binding.ToolCalls != 1 || !digest.MatchString(binding.ReplayRecordingDigest))) {
			return nil, errors.New("invalid approved pipeline binding")
		}
		bindings[p] = binding
	}
	return &Adapter{scope: o.Scope, credential: sha256.Sum256([]byte("Bearer " + o.Token)), bindings: bindings,
		governance: o.Governance, registry: o.Registry, db: o.DB, poll: o.PollInterval, cleanup: o.CleanupTimeout}, nil
}

type cost struct {
	Currency string `json:"currency"`
	Micros   uint64 `json:"micros"`
}

type trial struct {
	Version        string               `json:"schema_version"`
	Dataset        xp.ArtifactReference `json:"dataset"`
	ScenarioID     string               `json:"scenario_id"`
	Recording      xp.ArtifactReference `json:"recording"`
	RecordingBytes []byte               `json:"recording_bytes_base64"`
	Scope          xp.Scope             `json:"scope"`
	ID             string               `json:"trial_id"`
	Pipeline       xp.PipelineReference `json:"pipeline"`
	Input          json.RawMessage      `json:"input"`
	Initial        xp.ArtifactReference `json:"initial_state"`
	Fixture        []byte               `json:"initial_state_bytes_base64"`
	MaxTurns       uint64               `json:"max_turns"`
	MaxTools       uint64               `json:"max_tool_calls"`
	MaxCost        cost                 `json:"max_cost"`
	Deadline       time.Time            `json:"deadline"`
}

type dispatch struct {
	RequestDigest string `json:"request_digest"`
	Session       string `json:"session_id,omitempty"`
	Run           string `json:"run_id,omitempty"`
	Execution     string `json:"execution_id,omitempty"`
}

var errSeen = errors.New("trial already dispatched")

func (a *Adapter) save(id string, d dispatch, first bool) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return a.db.Update(func(tx *bolt.Tx) error {
		scope := a.scope.OrganizationID + "/" + a.scope.ProjectID + "/" + a.scope.EnvironmentID
		bucket, err := tx.CreateBucketIfNotExists([]byte(scope))
		if err != nil {
			return err
		}
		if first && bucket.Get([]byte(id)) != nil {
			return errSeen
		}
		return bucket.Put([]byte(id), raw)
	})
}

func (a *Adapter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/v1/offline-trials" || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if !a.authorized(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	var t trial
	if !contracts.BoundedNumbers(raw) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if json.Unmarshal(raw, &t) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	schema := offline.RepeatedSchema + "SupportedTrial"
	if t.Version == "1.2.0" {
		schema = replay.Schema + "Trial"
	}
	if _, err := contracts.Validate(schema, raw); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if t.Scope != a.scope {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	binding, found := a.bindings[t.Pipeline]
	if !found || t.MaxTurns == 0 || binding.ToolCalls > t.MaxTools || t.MaxCost.Currency != "USD" || !t.Deadline.After(time.Now()) ||
		len(t.Input) > 16<<10 || len(t.Fixture) == 0 || len(t.Fixture) > maxFixture ||
		t.Initial.Digest != binding.InitialDigest || objectstore.Digest(t.Fixture) != t.Initial.Digest {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	if t.Recording.Digest != binding.ReplayRecordingDigest {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	if t.Version == "1.2.0" {
		player, err := replay.Load(replay.Scenario{Scope: t.Scope, DatasetDigest: t.Dataset.Digest, ID: t.ScenarioID},
			t.Recording, t.RecordingBytes, int64(binding.ToolCalls))
		if err != nil || player.InteractionCount() != 1 {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
	}
	ctx, cancel := context.WithDeadline(r.Context(), t.Deadline)
	defer cancel()
	manifest, err := a.registry.Get(ctx, t.Scope, cp.Pipelines, t.Pipeline.PipelineID, t.Pipeline.PipelineVersion)
	if err != nil || !binding.matches(t.Scope, manifest) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	d := dispatch{RequestDigest: objectstore.Digest(raw)}
	if err := a.save(t.ID, d, true); err != nil {
		if errors.Is(err, errSeen) {
			w.WriteHeader(http.StatusConflict)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return
	}
	result, err := a.execute(ctx, executionRequest{
		ID: t.ID, Input: string(t.Input), Objective: "Evaluate one published offline scenario",
		Deadline: t.Deadline, MaxCost: t.MaxCost.Micros, Recording: t.Recording.Digest,
	}, binding, d)
	if err != nil || ctx.Err() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	body, err := json.Marshal(offlineReceipt(t, binding, result))
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if result.traceparent != "" {
		w.Header().Set("Traceparent", result.traceparent)
	}
	_, _ = w.Write(body)
}

func (a *Adapter) authorized(r *http.Request) bool {
	return authorized(r, a.credential)
}

func authorized(r *http.Request, credential [32]byte) bool {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return false
	}
	provided := sha256.Sum256([]byte(values[0]))
	return subtle.ConstantTimeCompare(provided[:], credential[:]) == 1
}

// Only whole-runtime treatment bundles are qualified by this adapter. Each
// approved mapping binds both the manifest and its immutable runtime artifact.
func (b Binding) matches(scope xp.Scope, raw []byte) bool {
	return b.matchesTurn(scope, raw, false)
}

func (b Binding) matchesTurn(scope xp.Scope, raw []byte, protected bool) bool {
	var manifest struct {
		xp.PipelineReference
		Scope      xp.Scope `json:"scope"`
		Components []struct {
			Role          string                `json:"role"`
			Artifact      xp.ArtifactReference  `json:"artifact"`
			Configuration *xp.ArtifactReference `json:"configuration"`
		} `json:"components"`
	}
	expected := 1
	if protected {
		expected++
	}
	if objectstore.Digest(raw) != b.ManifestDigest || json.Unmarshal(raw, &manifest) != nil ||
		manifest.Scope != scope || manifest.PipelineReference != b.Pipeline || len(manifest.Components) != expected {
		return false
	}
	var runtime, guardrail bool
	for _, component := range manifest.Components {
		switch component.Role {
		case "runtime":
			runtime = component.Artifact.Digest == b.ArtifactDigest && component.Configuration == nil
		case "guardrail":
			guardrail = component.Artifact.MediaType == "application/json" && component.Configuration == nil
		}
	}
	return runtime && guardrail == protected
}

type record = map[string]any

type executionRequest struct {
	ID, Input, Objective, Recording string
	WorkspaceFile                   string
	Deadline                        time.Time
	MaxCost                         uint64
	Protected                       *protectedDispatch
}

type executionResult struct {
	outcome
	id, session, workspaceID string
	micros                   uint64
	traceparent              string
}

func (a *Adapter) execute(ctx context.Context, t executionRequest, b Binding, d dispatch) (executionResult, error) {
	key := d.RequestDigest[7:]
	// Each dispatch gets a fresh Session even when the starting artifact matches.
	var session struct {
		ID        string `json:"id"`
		Authority string `json:"authority_mode"`
		Runtime   string `json:"agent_runtime_spec_id"`
		Profile   string `json:"runtime_profile_id"`
		Workspace string `json:"workspace_id"`
	}
	if err := b.Runtime.read(ctx, http.MethodPost, "/v1/sessions", key, "", record{
		"agent_runtime_spec_id": b.RuntimeSpec, "runtime_profile_id": b.Profile,
		"source": record{"kind": "artifact", "reference": b.SourceReference, "digest": b.InitialDigest},
	}, http.StatusCreated, &session); err != nil || !runtimeID.MatchString(session.ID) ||
		session.Authority != "thinkpixelag" || session.Runtime != b.RuntimeSpec || session.Profile != b.Profile ||
		t.WorkspaceFile != "" && !runtimeID.MatchString(session.Workspace) {
		return executionResult{}, errors.New("governed sandbox session unavailable")
	}
	d.Session = session.ID
	if err := a.save(t.ID, d, false); err != nil {
		return executionResult{}, err
	}
	sessionPath := "/v1/sessions/" + d.Session
	version, err := readyVersion(ctx, b.Runtime, sessionPath, d.Session)
	if err != nil {
		return executionResult{}, err
	}

	seconds := min(int64(time.Until(t.Deadline.Add(-a.cleanup))/time.Second)-1, 604800)
	if seconds < 1 {
		return executionResult{}, errors.New("execution deadline elapsed")
	}
	var run struct {
		ID       string `json:"id"`
		Agent    string `json:"agent_id"`
		Version  string `json:"version_digest"`
		State    string `json:"state"`
		Envelope struct {
			Deadline time.Time `json:"run_deadline"`
		} `json:"envelope"`
	}
	err = a.governance.read(ctx, http.MethodPost, "/v1/agents/"+b.AgentID+"/runs", key, "", record{
		"objective":                t.Objective,
		"requested_version_digest": b.VersionDigest,
		"constraints":              record{"max_execution_time_seconds": seconds, "max_tool_calls": b.ToolCalls, "max_budget_usd_microunits": t.MaxCost},
	}, http.StatusCreated, &run)
	if err != nil || !runtimeID.MatchString(run.ID) {
		return executionResult{}, errors.New("Run admission unavailable")
	}
	d.Run = run.ID
	var terminal bool
	defer func() {
		if !terminal {
			cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.cleanup)
			defer cancel()
			_ = a.governance.read(cancelCtx, http.MethodPost, "/v1/runs/"+d.Run+"/cancel", key, "",
				record{"reason_code": "xp_trial_unconfirmed"}, http.StatusOK, nil)
			if t.Protected != nil && d.Execution != "" {
				err := a.waitComputeRelease(cancelCtx, b.Runtime, "/v1/executions/"+d.Execution, d, "")
				t.Protected.span.SetAttributes(attribute.Bool("thinkpixelar.compute_release_confirmed", err == nil))
			}
		}
	}()
	if run.Agent != b.AgentID || run.Version != b.VersionDigest || run.State != "ADMITTED" ||
		run.Envelope.Deadline.After(t.Deadline) || !run.Envelope.Deadline.After(time.Now()) {
		return executionResult{}, errors.New("Run admission did not bind the approved version and deadline")
	}
	if err := a.save(t.ID, d, false); err != nil {
		return executionResult{}, err
	}
	if t.Protected != nil {
		unbind := t.Protected.bind(d)
		defer unbind()
	}
	var execution struct {
		ID        string `json:"id"`
		Session   string `json:"session_id"`
		Authority string `json:"authority_mode"`
	}
	request := record{"run_reference": d.Run, "input": t.Input}
	if t.Recording != "" {
		request["replay_recording_digest"] = t.Recording
	}
	headers, err := b.Runtime.readResponse(ctx, http.MethodPost, sessionPath+"/executions", key, strconv.Quote(strconv.FormatUint(version, 10)),
		request, http.StatusCreated, &execution)
	if err != nil ||
		!runtimeID.MatchString(execution.ID) || execution.Session != d.Session || execution.Authority != "thinkpixelag" {
		return executionResult{}, errors.New("governed execution was not confirmed")
	}
	d.Execution = execution.ID
	if t.Protected != nil {
		t.Protected.span.SetAttributes(attribute.String("thinkpixelar.execution.id", d.Execution))
	}
	if err := a.save(t.ID, d, false); err != nil {
		return executionResult{}, err
	}
	executionPath := "/v1/executions/" + d.Execution
	observed, err := readOutcome(ctx, b.Runtime, executionPath, d, b.InitialDigest, b.ToolCalls, t.Recording)
	if err != nil {
		return executionResult{}, err
	}
	if err := a.waitComputeRelease(ctx, b.Runtime, executionPath, d, observed.state); err != nil {
		return executionResult{}, err
	}
	terminal = true
	if t.WorkspaceFile != "" && observed.state == "SUCCEEDED" &&
		(observed.workspaceFile != t.WorkspaceFile || !digest.MatchString(observed.workspaceDigest)) {
		return executionResult{}, errors.New("runtime did not confirm the approved Workspace file")
	}
	micros := observed.nanoUSD/1000 + (observed.nanoUSD%1000+999)/1000
	if micros > t.MaxCost {
		return executionResult{}, errors.New("measured model cost exceeded the approved cap")
	}
	var parent string
	if values := headers.Values("Traceparent"); len(values) == 1 && len(values[0]) <= 512 {
		parent = values[0]
	}
	return executionResult{outcome: observed, id: d.Execution, session: d.Session, workspaceID: session.Workspace,
		micros: micros, traceparent: parent}, nil
}

func offlineReceipt(t trial, b Binding, result executionResult) record {
	response := record{"schema_version": "1.0.0", "scope": t.Scope, "trial_id": t.ID, "execution_id": result.id,
		"pipeline": t.Pipeline, "initial_state_digest": b.InitialDigest, "turns": 1, "tool_calls": result.toolCalls,
		"cost": cost{Currency: "USD", Micros: result.micros}, "status": "failed"}
	if t.Recording.Digest != "" {
		response["schema_version"] = "1.2.0"
		response["recording_digest"] = t.Recording.Digest
	}
	output := bytes.TrimSpace(result.reply)
	if result.replayDiverged {
		response["status"] = "replay_diverged"
	} else if result.state == "SUCCEEDED" && len(output) != 0 && output[0] == '{' && json.Valid(output) && contracts.BoundedNumbers(output) {
		response["status"] = "completed"
		response["outcomes"] = json.RawMessage(output)
		finalState := record{}
		if b.ToolCalls != 0 {
			finalState["workspace_artifact_digest"] = result.workspaceDigest
		}
		response["final_state"] = finalState
	}
	return response
}

func readyVersion(ctx context.Context, runtime *Service, path, id string) (uint64, error) {
	var version uint64
	err := runtime.events(ctx, path+"/events/stream", func(e event) (bool, error) {
		if e.Session != id {
			return false, errors.New("runtime session event identity mismatch")
		}
		if e.Type == "session.state_changed" && e.Source == "agent-runtime" {
			var state struct {
				State string `json:"state"`
			}
			if json.Unmarshal(e.Payload, &state) == nil && state.State == "READY" && e.Version > 0 {
				version = e.Version
				return true, nil
			}
		}
		return false, nil
	})
	return version, err
}

type outcome struct {
	state           string
	nanoUSD         uint64
	reply           []byte
	startedAt       time.Time
	finishedAt      time.Time
	toolCalls       uint64
	workspaceDigest string
	workspaceFile   string
	replayDiverged  bool
	modelFallback   *modelFallbackReceipt
	toolDiagnostics *toolDiagnosticsReceipt
}

type modelFallbackReceipt struct {
	Version string `json:"schema_version"`
	From    string `json:"from_route"`
	To      string `json:"to_route"`
	Reason  string `json:"reason"`
	Count   uint64 `json:"count"`
}

func readOutcome(ctx context.Context, runtime *Service, path string, d dispatch, initialDigest string, toolLimit uint64, recordingDigest string) (outcome, error) {
	var result outcome
	var started string
	var messages = make(map[string][]byte)
	err := runtime.events(ctx, path+"/events/stream", func(e event) (bool, error) {
		if e.Execution != d.Execution || e.Session != d.Session {
			return false, errors.New("runtime execution event identity mismatch")
		}
		switch e.Type {
		case "execution.started":
			var proof struct {
				Digest string  `json:"initial_workspace_artifact_digest"`
				Tools  *uint64 `json:"tool_calls_limit"`
			}
			if started != "" || !runtimeID.MatchString(e.Attempt) || e.Source != "agent-runtime" ||
				json.Unmarshal(e.Payload, &proof) != nil || proof.Digest != initialDigest || proof.Tools == nil || *proof.Tools != toolLimit {
				return false, errors.New("runtime did not confirm the starting fixture and tool grant")
			}
			started = e.Attempt
			result.startedAt = e.OccurredAt
		case "assistant.message.delta", "assistant.message.completed":
			var item struct {
				ID   string `json:"message_id"`
				Text string `json:"text"`
			}
			if e.Attempt != started || started == "" || json.Unmarshal(e.Payload, &item) != nil ||
				item.ID == "" || len(messages[item.ID])+len(item.Text) > maxFixture {
				return false, errors.New("unsupported runtime outcome")
			}
			if e.Type == "assistant.message.delta" {
				messages[item.ID] = append(messages[item.ID], item.Text...)
			} else {
				result.reply = messages[item.ID]
				delete(messages, item.ID)
			}
		case "execution.completed", "execution.failed":
			var receipt struct {
				State           string                  `json:"state"`
				Reason          string                  `json:"reason_code"`
				RecordingDigest string                  `json:"replay_recording_digest"`
				Cost            *uint64                 `json:"model_cost_nano_usd"`
				ToolCalls       *uint64                 `json:"tool_calls"`
				Workspace       string                  `json:"final_workspace_artifact_digest"`
				WorkspaceFile   string                  `json:"final_workspace_artifact_file"`
				ModelFallback   *modelFallbackReceipt   `json:"model_fallback"`
				ToolDiagnostics *toolDiagnosticsReceipt `json:"tool_diagnostics"`
			}
			if e.Attempt != started || started == "" || e.Source != "agent-runtime" ||
				json.Unmarshal(e.Payload, &receipt) != nil || receipt.Cost == nil ||
				!(receipt.State == "SUCCEEDED" && e.Type == "execution.completed" || receipt.State == "FAILED" && e.Type == "execution.failed") {
				return false, errors.New("runtime did not confirm terminal model usage")
			}
			if receipt.RecordingDigest != recordingDigest ||
				(receipt.Reason == "REPLAY_DIVERGED" && (recordingDigest == "" || receipt.State != "FAILED")) {
				return false, errors.New("runtime did not confirm the requested recorded playback")
			}
			result.replayDiverged = receipt.Reason == "REPLAY_DIVERGED"
			if receipt.ToolCalls != nil && *receipt.ToolCalls > toolLimit {
				return false, errors.New("runtime reported usage above the tool ceiling")
			}
			if toolLimit > 0 {
				if receipt.ToolCalls == nil ||
					(receipt.State == "SUCCEEDED" && !digest.MatchString(receipt.Workspace)) {
					return false, errors.New("runtime did not confirm bounded tool usage and Workspace observation")
				}
				result.toolCalls = *receipt.ToolCalls
			}
			result.workspaceDigest, result.workspaceFile = receipt.Workspace, receipt.WorkspaceFile
			result.modelFallback = receipt.ModelFallback
			if receipt.ToolDiagnostics != nil && receipt.ToolDiagnostics.RunID != d.Run {
				return false, errors.New("runtime tool evidence does not belong to the execution Run")
			}
			result.toolDiagnostics = receipt.ToolDiagnostics
			result.state, result.nanoUSD = receipt.State, *receipt.Cost
			result.finishedAt = e.OccurredAt
			return true, nil
		}
		return false, nil
	})
	return result, err
}

func (a *Adapter) waitComputeRelease(ctx context.Context, runtime *Service, path string, d dispatch, state string) error {
	ticker := time.NewTicker(a.poll)
	defer ticker.Stop()
	for {
		var status struct {
			ID       string `json:"id"`
			Session  string `json:"session_id"`
			Run      string `json:"run_reference"`
			State    string `json:"state"`
			Released *bool  `json:"compute_release_confirmed"`
		}
		err := runtime.read(ctx, http.MethodGet, path+"?include=compute_release", "", "", nil, http.StatusOK, &status)
		if err != nil || status.ID != d.Execution || status.Session != d.Session || status.Run != d.Run ||
			state != "" && status.State != state || status.Released == nil {
			return errors.New("runtime compute release evidence unavailable")
		}
		if *status.Released && (state != "" || status.State == "CANCELLED" || status.State == "FAILED" || status.State == "TIMED_OUT") {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
