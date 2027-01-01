package shadow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	"thinkpixelxp/offline/transport"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
)

const (
	schema       = "urn:thinkpixel:xp:shadow:1.0.0#/$defs/"
	version      = "1.0.0"
	maxTurnBytes = 64 << 10
	maxWireBytes = 128 << 10
	maxInteger   = 9007199254740991
)

type pin struct {
	Pipeline  xp.PipelineReference `json:"pipeline"`
	Manifest  string               `json:"manifest_digest"`
	Execution string               `json:"execution_id"`
}

type turn struct {
	Version string   `json:"schema_version"`
	Scope   xp.Scope `json:"scope"`
	pin
	Purpose            string    `json:"execution_purpose"`
	Policy             string    `json:"side_effect_policy"`
	Input              string    `json:"input"`
	MaxCost            uint64    `json:"max_cost_micros"`
	Deadline           time.Time `json:"deadline"`
	WorkspaceWriteFile string    `json:"workspace_write_file,omitempty"`
}

type cost struct {
	Currency string `json:"currency"`
	Micros   uint64 `json:"micros"`
}

type receipt struct {
	Outcome     string                           `json:"outcome"`
	Cost        *cost                            `json:"cost,omitempty"`
	Millis      *uint64                          `json:"duration_ms,omitempty"`
	Workspace   *contracts.WorkspaceObservation  `json:"workspace,omitempty"`
	Diagnostics *contracts.ShadowTurnDiagnostics `json:"diagnostics,omitempty"`
}

type terminal struct {
	Version string   `json:"schema_version"`
	Scope   xp.Scope `json:"scope"`
	pin
	Purpose string `json:"execution_purpose"`
	Reply   string `json:"reply"`
	receipt
	priorContext json.RawMessage
}

type runtime struct {
	url           string
	host          string
	token         string
	pipeline      xp.PipelineReference
	digest        string
	guardrails    []string
	cap           uint64
	workspaceFile string
	diagnostics   bool
}

func serviceURL(raw string, loopback bool, allowPath bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || u.RawPath != "" || (!allowPath && u.Path != "" && u.Path != "/") {
		return nil, errors.New("invalid service URL")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback && net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, errors.New("service URL requires HTTPS or explicitly enabled literal loopback")
	}
	return u, nil
}

func bind(ctx context.Context, cfg runtimeConfig, scope xp.Scope, registry *transport.Endpoint, loopback bool) (runtime, error) {
	p := cfg.Pipeline
	if !cp.ValidID(p.PipelineID) || p.PipelineVersion <= 0 || p.PipelineVersion > 2147483647 || cfg.MaxCost == 0 || cfg.MaxCost > maxInteger {
		return runtime{}, errors.New("invalid runtime pipeline or cost cap")
	}
	u, err := serviceURL(cfg.URL, loopback, false)
	if err != nil {
		return runtime{}, err
	}
	token, err := loadToken(cfg.TokenFile)
	if err != nil {
		return runtime{}, err
	}
	raw, err := registry.Get(ctx, scope, cp.Pipelines, p.PipelineID, p.PipelineVersion)
	if err != nil {
		return runtime{}, errors.New("published pipeline unavailable")
	}
	var identity struct {
		Scope xp.Scope `json:"scope"`
		xp.PipelineReference
		Components []struct {
			Role     string               `json:"role"`
			Artifact xp.ArtifactReference `json:"artifact"`
		} `json:"components"`
	}
	if !decode(contracts.Semantic+"PipelineManifest", raw, &identity) || identity.Scope != scope || identity.PipelineReference != p {
		return runtime{}, errors.New("published pipeline identity mismatch")
	}
	var guardrails []string
	for _, component := range identity.Components {
		if component.Role == "guardrail" && component.Artifact.MediaType == "application/json" {
			guardrails = append(guardrails, component.Artifact.Digest)
		}
	}
	u.Path = "/v1/pipeline-turns"
	port := u.Port()
	if port == "" {
		port = "443"
		if u.Scheme == "http" {
			port = "80"
		}
	}
	number, err := strconv.ParseUint(port, 10, 16)
	if err != nil || number == 0 {
		return runtime{}, errors.New("invalid runtime port")
	}
	return runtime{url: u.String(), host: net.JoinHostPort(u.Hostname(), strconv.FormatUint(number, 10)), token: token,
		pipeline: p, digest: objectstore.Digest(raw), guardrails: guardrails, cap: cfg.MaxCost, workspaceFile: cfg.WorkspaceWriteFile, diagnostics: cfg.Diagnostics}, nil
}

// decode checks strict JSON before converting the schema's normalized integers.
func decode(schemaID string, raw []byte, target any) bool {
	if !contracts.BoundedNumbers(raw) {
		return false
	}
	doc, err := contracts.Validate(schemaID, raw)
	if err != nil {
		return false
	}
	normalized, err := json.Marshal(doc)
	return err == nil && json.Unmarshal(normalized, target) == nil
}

func jsonContent(h http.Header) bool {
	return hasMediaType(h, "application/json")
}

func hasMediaType(h http.Header, expected string) bool {
	media, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	return err == nil && media == expected
}

func (s *server) execute(ctx context.Context, req turn, target runtime, session *sessionTurn) (terminal, *telemetry.TraceCorrelation, bool) {
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	var payload any = req
	if session != nil {
		payload = session
	} else if s.breaker != nil {
		payload = protectedTurn{Version: "1.0.0", Turn: req}
	}
	if enc.Encode(payload) != nil || body.Len() > maxWireBytes {
		return terminal{}, nil, false
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, target.url, &body)
	if err != nil {
		return terminal{}, nil, false
	}
	r.Header.Set("Authorization", "Bearer "+target.token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(r.Header))
	res, err := s.client.Do(r)
	if err != nil {
		return terminal{}, nil, false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !jsonContent(res.Header) {
		return terminal{}, nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxWireBytes+1))
	if err != nil || len(raw) > maxWireBytes {
		return terminal{}, nil, false
	}
	var result terminal
	if session == nil {
		receiptSchema := schema + "Receipt"
		switch req.Version {
		case contracts.ShadowWorkspaceVersion:
			receiptSchema = contracts.ShadowWorkspace + "Receipt"
		case contracts.ShadowDiagnosticsVersion:
			receiptSchema = contracts.ShadowDiagnostics + "Receipt"
		}
		if !decode(receiptSchema, raw, &result) ||
			result.Workspace != nil && result.Workspace.File != req.WorkspaceWriteFile ||
			result.Outcome == "completed" && req.WorkspaceWriteFile != "" && result.Workspace == nil {
			return terminal{}, nil, false
		}
	} else {
		var reply sessionReceipt
		if !decode(sessionSchema+"SessionReceipt", raw, &reply) || reply.SessionID != session.SessionID {
			return terminal{}, nil, false
		}
		result = reply.Receipt
		result.priorContext = reply.PriorContext
	}
	if result.pin != req.pin || result.Scope != req.Scope || result.Purpose != req.Purpose || result.Cost.Micros > req.MaxCost {
		return terminal{}, nil, false
	}
	if result.Diagnostics != nil {
		for _, event := range result.Diagnostics.Events {
			if event.Kind == "model_fallback" && event.FromRoute == event.ToRoute {
				return terminal{}, nil, false
			}
		}
	}
	var correlation *telemetry.TraceCorrelation
	if values := res.Header.Values("Traceparent"); len(values) == 1 && len(values[0]) <= 512 {
		carrier := propagation.MapCarrier{"traceparent": values[0]}
		reported := propagation.TraceContext{}.Extract(context.Background(), carrier)
		sc := trace.SpanContextFromContext(reported)
		sent := trace.SpanContextFromContext(ctx)
		if sc.IsValid() && sc.TraceID() == sent.TraceID() && sc.SpanID() != sent.SpanID() {
			correlation = telemetry.Correlation(reported)
		}
	}
	return result, correlation, true
}
