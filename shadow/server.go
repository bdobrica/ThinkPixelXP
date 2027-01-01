package shadow

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"thinkpixelxp/breakers"
	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
)

type arm struct {
	pin
	receipt
	Trace *telemetry.TraceCorrelation `json:"trace,omitempty"`
}

type comparison struct {
	Version   string   `json:"schema_version"`
	Scope     xp.Scope `json:"scope"`
	ID        string   `json:"comparison_id"`
	Control   arm      `json:"control"`
	Candidate arm      `json:"candidate"`
}

type server struct {
	lifetime                         context.Context
	scope                            xp.Scope
	control, candidate               runtime
	session                          *sessionConfig
	breaker                          *breakerLane
	assigned                         *assignedLane
	protectedOwner                   *servingOwner
	latency                          *latencyPublisher
	resumeKey                        *[32]byte
	serveKey, inspectKey             [32]byte
	requestTimeout, candidateTimeout time.Duration
	tracer                           trace.Tracer
	client                           *http.Client
	journal                          *bolt.DB
	operatorView                     http.Handler
	bucket                           []byte
	slots                            chan struct{}
	pending                          sync.Map
	workers                          sync.WaitGroup
	admission                        sync.Mutex
	stopped                          bool
}

func key(token string) [32]byte { return sha256.Sum256([]byte("Bearer " + token)) }

func authorized(r *http.Request, hash [32]byte) bool {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return false
	}
	actual := sha256.Sum256([]byte(values[0]))
	return subtle.ConstantTimeCompare(actual[:], hash[:]) == 1
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/v1/turns":
		if !authorized(r, s.serveKey) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.serve(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/v1/breakers/reservations" && s.breaker != nil:
		s.breaker.reserveStep(w, r)
	case r.Method == http.MethodGet && s.breaker != nil &&
		(r.URL.Path == "/v1/breakers/audit" || r.URL.Path == "/v1/breakers/status"):
		if !authorized(r, s.inspectKey) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/breakers/status" {
			s.breaker.status(w, r)
		} else {
			s.breaker.audit(w, r)
		}
	case r.Method == http.MethodPost && r.URL.Path == "/v1/breakers/resume" && s.resumeKey != nil:
		if !authorized(r, *s.resumeKey) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.breaker.resume(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/comparisons/") && s.journal != nil:
		if !authorized(r, s.inspectKey) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.inspect(w, strings.TrimPrefix(r.URL.Path, "/v1/comparisons/"))
	case r.Method == http.MethodGet && s.operatorView != nil:
		s.operatorView.ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *server) serve(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxTurnBytes))
	var input struct {
		Input  string `json:"input"`
		Shadow bool   `json:"shadow"`
	}
	inputSchema := schema + "Input"
	if s.session != nil {
		inputSchema = sessionSchema + "Input"
	}
	acceptedContent := jsonContent(r.Header) || s.breaker != nil && hasMediaType(r.Header, protectedTurnMediaType)
	if err != nil || !acceptedContent || !decode(inputSchema, raw, &input) || strings.TrimSpace(input.Input) == "" {
		http.Error(w, "invalid turn input", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.requestTimeout)
	defer cancel()
	if s.protectedOwner != nil {
		s.protectedOwner.forward(ctx, s.client, w, raw)
		return
	}
	req := s.newTurn(ctx, s.control, "production", "runtime_authorized", input.Input)
	var protected *protectedExecution
	var assignment *xp.Assignment
	if s.breaker != nil {
		var ok bool
		protected, ok = s.breaker.begin(ctx, req.Execution)
		if !ok {
			http.Error(w, "assigned variant unavailable", http.StatusServiceUnavailable)
			return
		}
		defer s.breaker.end(protected)
		assignment = &protected.assignment
	} else if s.assigned != nil {
		assignment = s.assigned.decide()
		if assignment == nil {
			http.Error(w, "assigned variant unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	if assignment != nil {
		w.Header().Set("X-XP-Execution-ID", req.Execution)
	}
	if protected != nil {
		if s.breaker.reserve(protected, req.Execution+".admit", breakers.Usage{}) != nil {
			http.Error(w, "assigned variant unavailable", http.StatusServiceUnavailable)
			return
		}
		ctx = protected.ctx
	}
	ctx, span := s.start(ctx, req)
	defer span.End()
	var session *sessionTurn
	if s.session != nil {
		session = &sessionTurn{Version: version, SessionID: s.session.ID,
			ShadowRequested: input.Shadow && s.journal != nil, Turn: req}
	}
	control, correlation, ok := s.execute(ctx, req, s.control, session)
	if protected != nil && (errors.Is(context.Cause(protected.ctx), breakers.ErrDenied) ||
		ok && control.Outcome == "completed" && s.breaker.reserve(protected, req.Execution+".expose", breakers.Usage{}) != nil) {
		http.Error(w, "assigned variant unavailable", http.StatusServiceUnavailable)
		return
	}
	if !ok || control.Outcome != "completed" {
		http.Error(w, "control turn unavailable", http.StatusBadGateway)
		if ok {
			s.scheduleLatency(assignment, control, correlation)
		}
		return
	}

	candidateInput := input.Input
	if session != nil {
		candidateInput = ""
		if session.ShadowRequested {
			candidateInput = s.session.candidateInput(input.Input, control.priorContext)
		}
	}
	if candidateInput != "" {
		if id := s.schedule(candidateInput, arm{control.pin, control.receipt, correlation}, span.SpanContext()); id != "" {
			w.Header().Set("X-XP-Comparison-ID", id)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"reply": control.Reply})
	s.scheduleLatency(assignment, control, correlation)
}

func (s *server) schedule(input string, control arm, servingSpan trace.SpanContext) string {
	s.admission.Lock()
	defer s.admission.Unlock()
	if s.stopped || s.journal == nil || s.lifetime.Err() != nil {
		return ""
	}
	select {
	case s.slots <- struct{}{}:
		id := rand.Text()
		s.pending.Store(id, struct{}{})
		s.workers.Go(func() { s.shadow(id, input, control, servingSpan) })
		return id
	default:
		return ""
	}
}

func (s *server) stop() {
	s.admission.Lock()
	defer s.admission.Unlock()
	s.stopped = true
}

func (s *server) newTurn(ctx context.Context, target runtime, purpose, policy, input string) turn {
	deadline, _ := ctx.Deadline()
	req := turn{
		Version: version, Scope: s.scope, pin: pin{target.pipeline, target.digest, rand.Text()},
		Purpose: purpose, Policy: policy, Input: input, MaxCost: target.cap, Deadline: deadline.UTC(),
	}
	if target.workspaceFile != "" {
		req.Version = contracts.ShadowWorkspaceVersion
		req.WorkspaceWriteFile = target.workspaceFile
	}
	if target.diagnostics {
		req.Version = contracts.ShadowDiagnosticsVersion
	}
	return req
}

func (s *server) start(ctx context.Context, req turn, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	opts = append(opts, trace.WithNewRoot(), trace.WithAttributes(
		telemetry.Purpose.String(req.Purpose),
		telemetry.PipelineID.String(req.Pipeline.PipelineID),
		telemetry.PipelineVersion.Int64(req.Pipeline.PipelineVersion),
		attribute.String("execution.id", req.Execution),
	))
	return s.tracer.Start(ctx, "xp.turn", opts...)
}

func (s *server) shadow(id, input string, control arm, servingSpan trace.SpanContext) {
	defer func() {
		s.pending.Delete(id)
		<-s.slots
	}()
	ctx, cancel := context.WithTimeout(s.lifetime, s.candidateTimeout)
	defer cancel()
	req := s.newTurn(ctx, s.candidate, "shadow", "deny", input)
	ctx, span := s.start(ctx, req, trace.WithLinks(trace.Link{SpanContext: servingSpan}))
	defer span.End()
	result := comparison{Version: req.Version, Scope: s.scope, ID: id, Control: control,
		Candidate: arm{pin: req.pin, receipt: receipt{Outcome: "unconfirmed"}}}
	if terminal, correlation, ok := s.execute(ctx, req, s.candidate, nil); ok {
		result.Candidate.receipt = terminal.receipt
		result.Candidate.Trace = correlation
	}
	raw, err := json.Marshal(result)
	if err == nil {
		err = s.journal.Update(func(tx *bolt.Tx) error { return tx.Bucket(s.bucket).Put([]byte(id), raw) })
	}
	if err != nil {
		log.Print("shadow comparison could not be saved")
	}
}

func (s *server) inspect(w http.ResponseWriter, id string) {
	if !cp.ValidID(id) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if _, running := s.pending.Load(id); running {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	var raw []byte
	err := s.journal.View(func(tx *bolt.Tx) error {
		raw = append(raw, tx.Bucket(s.bucket).Get([]byte(id))...)
		return nil
	})
	switch {
	case err != nil:
		http.Error(w, "comparison unavailable", http.StatusServiceUnavailable)
	case len(raw) == 0:
		w.WriteHeader(http.StatusNotFound)
	default:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	}
}
