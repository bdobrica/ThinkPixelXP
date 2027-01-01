package thinkpixel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"thinkpixelxp/breakers"
	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
)

const (
	turnSchema  = "urn:thinkpixel:xp:shadow:1.0.0#/$defs/Turn"
	maxTurnCost = 9007199254740991
)

var diagnosticRoute = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

type FallbackRoutes struct {
	Primary string `json:"primary"`
	Backup  string `json:"backup"`
}

// TurnOptions binds one deployment-owned profile to the stateless turn contract.
type TurnOptions struct {
	Purpose            string
	MaxCost            uint64
	Timeout            time.Duration
	Tracer             trace.Tracer
	WorkspaceWriteFile string
	Breaker            *TurnBreaker
	Fallback           *FallbackRoutes
	ToolDiagnostics    *ToolDiagnostics
}

type turnAdapter struct {
	*Adapter
	options TurnOptions
	binding Binding
	gate    *modelGate
}

// NewTurn serves the governed stateless protocol for exactly one purpose and
// pinned pipeline. Provision AR to enforce its tool grant and isolate the
// candidate's storage and network before running this handler.
func NewTurn(adapter Options, options TurnOptions) (http.Handler, error) {
	a, err := New(adapter)
	if err != nil {
		return nil, err
	}
	if (options.Purpose != "production" && options.Purpose != "shadow") || len(adapter.Bindings) != 1 ||
		options.MaxCost == 0 || options.MaxCost > maxTurnCost || options.Tracer == nil ||
		options.Timeout <= 2*time.Second || options.Timeout-2*time.Second <= adapter.CleanupTimeout {
		return nil, errors.New("invalid governed turn profile")
	}
	binding := adapter.Bindings[0]
	if binding.ReplayRecordingDigest != "" ||
		adapter.Token == adapter.Governance.token || adapter.Token == binding.Runtime.token || adapter.Governance.token == binding.Runtime.token {
		return nil, errors.New("governed turns require distinct caller, AG, and AR credentials and live inputs")
	}
	if t := options.ToolDiagnostics; t != nil {
		if options.Purpose != "shadow" || binding.ToolCalls != 1 || options.Fallback != nil ||
			options.WorkspaceWriteFile != "" || !t.valid() {
			return nil, errors.New("governed tool diagnostics require one pinned shadow tool and pre-tool policy")
		}
	} else if binding.ToolCalls != 0 {
		return nil, errors.New("governed turns require zero tools unless shadow tool diagnostics are configured")
	}
	if options.WorkspaceWriteFile != "" && (options.Purpose != "shadow" || !contracts.ValidWorkspaceFile(options.WorkspaceWriteFile)) {
		return nil, errors.New("workspace_write_file requires an approved shadow filename")
	}
	if f := options.Fallback; f != nil &&
		(options.Purpose != "shadow" || !diagnosticRoute.MatchString(f.Primary) ||
			!diagnosticRoute.MatchString(f.Backup) || f.Primary == f.Backup) {
		return nil, errors.New("governed diagnostics require two distinct pinned shadow routes")
	}
	handler := &turnAdapter{Adapter: a, options: options, binding: binding}
	if b := options.Breaker; b != nil {
		if options.Purpose != "production" || b.XP == nil || b.XP.token != adapter.Token || !runtimeID.MatchString(b.RuntimeTenant) ||
			!validToken(b.GatewayToken) || b.GatewayToken == adapter.Token ||
			b.GatewayToken == adapter.Governance.token || b.GatewayToken == binding.Runtime.token {
			return nil, errors.New("invalid governed breaker profile")
		}
		handler.gate = newModelGate(b)
	}
	return handler, nil
}

type turnRequest struct {
	Version            string               `json:"schema_version"`
	Scope              xp.Scope             `json:"scope"`
	Pipeline           xp.PipelineReference `json:"pipeline"`
	Manifest           string               `json:"manifest_digest"`
	ID                 string               `json:"execution_id"`
	Purpose            string               `json:"execution_purpose"`
	Input              string               `json:"input"`
	MaxCost            uint64               `json:"max_cost_micros"`
	Deadline           time.Time            `json:"deadline"`
	WorkspaceWriteFile string               `json:"workspace_write_file"`
}

func (a *turnAdapter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.gate != nil && r.Method == http.MethodPost && r.URL.Path == modelReservationPath && r.URL.RawQuery == "" {
		a.reserveModel(w, r)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != "/v1/pipeline-turns" || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	if !a.authorized(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || media != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128<<10))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	var turn turnRequest
	if !contracts.BoundedNumbers(raw) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	requestSchema := turnSchema
	if a.gate != nil {
		requestSchema = protectedTurnSchema
	}
	if a.options.WorkspaceWriteFile != "" {
		requestSchema = contracts.ShadowWorkspace + "Turn"
	}
	if a.options.Fallback != nil || a.options.ToolDiagnostics != nil {
		requestSchema = contracts.ShadowDiagnostics + "Turn"
	}
	doc, err := contracts.Validate(requestSchema, raw)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if a.gate != nil {
		doc = doc["turn"].(map[string]any)
	}
	normalized, err := json.Marshal(doc)
	if err != nil || json.Unmarshal(normalized, &turn) != nil || strings.TrimSpace(turn.Input) == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if turn.Scope != a.scope || turn.Purpose != a.options.Purpose || turn.WorkspaceWriteFile != a.options.WorkspaceWriteFile {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	binding := a.binding
	if turn.Pipeline != binding.Pipeline || turn.Manifest != binding.ManifestDigest ||
		time.Until(turn.Deadline) <= a.cleanup+2*time.Second {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	now := time.Now()
	deadline := turn.Deadline
	if local := now.Add(a.options.Timeout); local.Before(deadline) {
		deadline = local
	}
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	if values := r.Header.Values("Traceparent"); len(values) == 1 && len(values[0]) <= 512 {
		ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": values[0]})
	}
	ctx, span := a.options.Tracer.Start(ctx, "thinkpixel.pipeline.turn", trace.WithSpanKind(trace.SpanKindServer), trace.WithAttributes(
		telemetry.Purpose.String(a.options.Purpose), telemetry.PipelineID.String(binding.Pipeline.PipelineID),
		telemetry.PipelineVersion.Int64(binding.Pipeline.PipelineVersion), attribute.String("execution.id", turn.ID),
	))
	defer span.End()
	manifest, err := a.registry.Get(ctx, a.scope, cp.Pipelines, turn.Pipeline.PipelineID, turn.Pipeline.PipelineVersion)
	if err != nil || !binding.matchesTurn(a.scope, manifest, a.gate != nil) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	d := dispatch{RequestDigest: objectstore.Digest(raw)}
	if err := a.save(turn.ID, d, true); err != nil {
		if errors.Is(err, errSeen) {
			w.WriteHeader(http.StatusConflict)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return
	}
	var protected *protectedDispatch
	if a.gate != nil {
		var stop context.CancelFunc
		ctx, stop = context.WithCancel(ctx)
		defer stop()
		protected = &protectedDispatch{gate: a.gate, ctx: ctx, cancel: stop, span: span, id: turn.ID}
		if err := protected.reserve(ctx, "agent-turn", breakers.Usage{AgentTurns: 1}); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	result, err := a.execute(ctx, executionRequest{
		ID: turn.ID, Input: turn.Input, Objective: "Execute one approved stateless turn", Deadline: deadline,
		MaxCost: min(turn.MaxCost, a.options.MaxCost), WorkspaceFile: a.options.WorkspaceWriteFile, Protected: protected,
	}, binding, d)
	if err != nil || ctx.Err() != nil || result.startedAt.IsZero() || result.finishedAt.Before(result.startedAt) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	span.SetAttributes(attribute.String("thinkpixelar.execution.id", result.id))
	duration := result.finishedAt.Sub(result.startedAt)
	millis := duration / time.Millisecond
	if duration%time.Millisecond != 0 {
		millis++
	}
	receipt := record{
		"schema_version": turn.Version, "scope": turn.Scope, "pipeline": turn.Pipeline,
		"manifest_digest": turn.Manifest, "execution_id": turn.ID, "execution_purpose": turn.Purpose,
		"outcome": "failed", "duration_ms": millis, "cost": cost{Currency: "USD", Micros: result.micros},
	}
	if pins := a.options.Fallback; pins != nil {
		fallback := result.modelFallback
		if fallback == nil || fallback.Version != "1.0.0" || fallback.From != pins.Primary ||
			fallback.To != pins.Backup || fallback.Reason != "provider_unavailable" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		diagnostics := contracts.ShadowTurnDiagnostics{
			Events: make([]contracts.ShadowEvent, min(fallback.Count, 32)), Truncated: fallback.Count > 32,
		}
		for i := range diagnostics.Events {
			diagnostics.Events[i] = contracts.ShadowEvent{
				Kind: "model_fallback", FromRoute: fallback.From, ToRoute: fallback.To, Reason: fallback.Reason,
			}
		}
		receipt["diagnostics"] = diagnostics
		if fallback.Count > 0 {
			span.AddEvent("model.fallback", trace.WithAttributes(
				attribute.String("model.route.from", fallback.From), attribute.String("model.route.to", fallback.To),
				attribute.String("model.fallback.reason", fallback.Reason),
			))
		}
	}
	if pins := a.options.ToolDiagnostics; pins != nil {
		events, ok := pins.events(result.toolDiagnostics, result.toolCalls)
		if !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		for _, event := range events {
			switch event.Kind {
			case "tool":
				span.AddEvent("tool.outcome", trace.WithAttributes(
					attribute.String("tool.id", event.ToolID), attribute.String("tool.outcome", event.Outcome),
				))
			case "guardrail":
				span.AddEvent("guardrail.decision", trace.WithAttributes(
					attribute.String("guardrail.policy", event.PolicyID), attribute.String("guardrail.stage", event.Stage),
					attribute.String("guardrail.decision", event.Decision),
				))
			}
		}
		receipt["diagnostics"] = contracts.ShadowTurnDiagnostics{Events: events}
	}
	if result.state == "SUCCEEDED" {
		receipt["outcome"] = "completed"
		receipt["reply"] = string(result.reply)
		if turn.WorkspaceWriteFile != "" {
			receipt["workspace"] = contracts.WorkspaceObservation{
				SessionID: result.session, WorkspaceID: result.workspaceID, File: turn.WorkspaceWriteFile,
				InitialDigest: binding.InitialDigest, FinalDigest: result.workspaceDigest,
			}
		}
	}
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(w.Header()))
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(receipt)
}
