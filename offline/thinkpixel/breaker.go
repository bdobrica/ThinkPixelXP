package thinkpixel

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"thinkpixelxp/breakers"
	"thinkpixelxp/contracts"
)

const protectedTurnSchema = "urn:thinkpixel:xp:breakers-serving:1.0.0#/$defs/Turn"
const modelReservationSchema = "urn:thinkpixel:xp:breakers-governed:1.0.0"
const modelReservationPath = "/v1/breakers/model-reservations"

// TurnBreaker configures the two trusted connections for a protected profile.
type TurnBreaker struct {
	XP            *Service
	GatewayToken  string
	RuntimeTenant string
}

type modelGate struct {
	xp      *Service
	gateway [32]byte
	tenant  string
	runs    sync.Map
}

type protectedDispatch struct {
	gate   *modelGate
	ctx    context.Context
	cancel context.CancelFunc
	span   trace.Span
	id     string
}

type protectedRun struct {
	turn    *protectedDispatch
	session string
}

func (p *protectedDispatch) bind(d dispatch) func() {
	p.span.SetAttributes(attribute.String("thinkpixelag.run.id", d.Run))
	p.gate.runs.Store(d.Run, protectedRun{turn: p, session: d.Session})
	return func() { p.gate.runs.Delete(d.Run) }
}

func (p *protectedDispatch) reserve(ctx context.Context, step string, usage breakers.Usage) error {
	return p.gate.xp.read(ctx, http.MethodPost, "/v1/breakers/reservations", "", "", record{
		"schema_version": "1.0.0", "execution_id": p.id, "step_id": step, "usage": usage,
	}, http.StatusNoContent, nil)
}

func (a *turnAdapter) reserveModel(w http.ResponseWriter, r *http.Request) {
	if !authorized(r, a.gate.gateway) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	raw, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	var step struct {
		Tenant    string `json:"tenant_id"`
		Execution string `json:"ar_execution_id"`
		ID        string `json:"step_id"`
		Cost      int64  `json:"cost_micros"`
		Tokens    int64  `json:"tokens"`
	}
	if err != nil || media != "application/json" || readErr != nil || !contracts.BoundedNumbers(raw) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if _, err := contracts.Validate(modelReservationSchema, raw); err != nil || json.Unmarshal(raw, &step) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if step.Tenant != a.gate.tenant {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	// AR has persisted the Execution by the time the gateway sees its key.
	// Resolve its Run even if the create response to this adapter is in flight.
	var execution struct {
		ID        string `json:"id"`
		Session   string `json:"session_id"`
		Run       string `json:"run_reference"`
		Authority string `json:"authority_mode"`
		State     string `json:"state"`
	}
	if err := a.binding.Runtime.read(r.Context(), http.MethodGet, "/v1/executions/"+step.Execution, "", "", nil, http.StatusOK, &execution); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	value, ok := a.gate.runs.Load(execution.Run)
	if !ok {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	run := value.(protectedRun)
	if run.turn.ctx.Err() != nil || execution.ID != step.Execution || execution.Session != run.session ||
		execution.Authority != "thinkpixelag" || (execution.State != "RUNNING" && execution.State != "MATERIALIZING") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	run.turn.span.SetAttributes(attribute.String("thinkpixelar.execution.id", step.Execution))
	if err := run.turn.reserve(r.Context(), "model."+step.ID, breakers.Usage{Cost: step.Cost, Tokens: step.Tokens}); err != nil {
		run.turn.cancel()
		w.WriteHeader(http.StatusForbidden)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func newModelGate(b *TurnBreaker) *modelGate {
	return &modelGate{
		xp: b.XP, gateway: sha256.Sum256([]byte("Bearer " + b.GatewayToken)), tenant: b.RuntimeTenant,
	}
}
