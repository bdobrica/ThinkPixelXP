// Package shadow serves scoped turns and records optional shadow comparisons.
package shadow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"thinkpixelxp/contracts"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/offline/transport"
	xp "thinkpixelxp/sdk/go/assignment"
)

type endpoint struct {
	URL       string `json:"url"`
	TokenFile string `json:"token_file"`
}

type runtimeConfig struct {
	endpoint
	Pipeline           xp.PipelineReference `json:"pipeline"`
	MaxCost            uint64               `json:"max_cost_micros"`
	WorkspaceWriteFile string               `json:"workspace_write_file"`
	Diagnostics        bool                 `json:"diagnostics"`
}

type sessionConfig struct {
	ID            string   `json:"id"`
	ContextFact   string   `json:"context_fact"`
	AllowedValues []string `json:"allowed_values"`
}

type config struct {
	Scope                   xp.Scope       `json:"scope"`
	ServeTokenFile          string         `json:"serve_token_file"`
	InspectTokenFile        string         `json:"inspect_token_file"`
	Registry                endpoint       `json:"registry"`
	Control                 runtimeConfig  `json:"control"`
	Candidate               *runtimeConfig `json:"candidate"`
	Session                 *sessionConfig `json:"session"`
	Breaker                 *breakerConfig `json:"breaker"`
	ProtectedOwner          *endpoint      `json:"protected_owner"`
	ServingLatencyTokenFile string         `json:"serving_latency_token_file"`
	ServingLatencyVersion   string         `json:"serving_latency_schema_version"`
	JournalPath             string         `json:"journal_path"`
	Listen                  string         `json:"listen"`
	TLSCertFile             string         `json:"tls_cert_file"`
	TLSKeyFile              string         `json:"tls_key_file"`
	AllowLoopbackHTTP       bool           `json:"allow_loopback_http"`
	RequestTimeout          string         `json:"request_timeout"`
	CandidateTimeout        string         `json:"candidate_timeout"`
	MaxInFlight             int            `json:"max_in_flight"`
	OTLPTracesURL           string         `json:"otlp_traces_url"`
	TraceUIURL              string         `json:"trace_ui_url"`

	Assignment *assignedServingConfig `json:"assignment"`
}

func loadFile(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("configuration file unavailable")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("configuration must be a regular file")
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, errors.New("configuration file unreadable or oversized")
	}
	return raw, nil
}

var bearer = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func loadToken(path string) (string, error) {
	raw, err := loadFile(path, 8192)
	if err != nil {
		return "", err
	}
	defer clear(raw)
	token := strings.TrimSpace(string(raw))
	if !bearer.MatchString(token) {
		return "", errors.New("invalid configured bearer credential")
	}
	return token, nil
}

func loadConfig(path string) (config, error) {
	raw, err := loadFile(path, 64<<10)
	if err != nil {
		return config{}, err
	}
	cfg := config{Listen: "127.0.0.1:8083", RequestTimeout: "30s", CandidateTimeout: "30s", MaxInFlight: 1}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF || !cp.ValidScope(cfg.Scope) {
		return config{}, errors.New("invalid shadow service configuration")
	}
	if cfg.ServingLatencyTokenFile != "" && cfg.Breaker == nil && cfg.Assignment == nil {
		return config{}, errors.New("serving latency requires an assignment-bound lane")
	}
	if cfg.Assignment != nil && (cfg.Breaker != nil || cfg.Candidate != nil || cfg.Session != nil) {
		return config{}, errors.New("assignment requires a dedicated stateless serving lane")
	}
	if cfg.Breaker != nil && (cfg.Candidate != nil || cfg.Session != nil) {
		return config{}, errors.New("breaker requires a dedicated stateless serving lane")
	}
	if b := cfg.Breaker; b != nil && (b.JetStream == nil) != (b.ResumeTokenFile == "") {
		return config{}, errors.New("breaker operator resume requires JetStream delivery and a separate resume credential")
	}
	if cfg.ProtectedOwner != nil && (cfg.Breaker != nil || cfg.Assignment != nil || cfg.Candidate != nil || cfg.Session != nil ||
		cfg.Registry != (endpoint{}) || cfg.Control != (runtimeConfig{}) || cfg.InspectTokenFile != "" ||
		cfg.JournalPath != "" || cfg.OTLPTracesURL != "" || cfg.TraceUIURL != "") {
		return config{}, errors.New("protected worker needs only its serving credential and the owner connection")
	}
	return cfg, nil
}

// Run starts the normal serving endpoint using operator-provided configuration.
func Run(parent context.Context, path string) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	if cfg.Control.WorkspaceWriteFile != "" || cfg.Candidate != nil && cfg.Candidate.WorkspaceWriteFile != "" &&
		!contracts.ValidWorkspaceFile(cfg.Candidate.WorkspaceWriteFile) {
		return errors.New("workspace_write_file requires an approved candidate filename")
	}
	if cfg.Control.Diagnostics {
		return errors.New("diagnostics requires a candidate runtime")
	}
	if cfg.TraceUIURL != "" {
		u, err := serviceURL(cfg.TraceUIURL, cfg.AllowLoopbackHTTP, true)
		if err != nil {
			return errors.New("trace_ui_url requires a trusted HTTPS base URL or explicitly enabled literal loopback")
		}
		cfg.TraceUIURL = strings.TrimRight(u.String(), "/")
	}
	timeout, err := time.ParseDuration(cfg.RequestTimeout)
	candidateTimeout, candidateErr := time.ParseDuration(cfg.CandidateTimeout)
	if err != nil || candidateErr != nil || timeout <= 0 || candidateTimeout <= 0 || cfg.MaxInFlight < 1 {
		return errors.New("invalid shadow limits")
	}
	tls := cfg.TLSCertFile != "" || cfg.TLSKeyFile != ""
	host, _, listenErr := net.SplitHostPort(cfg.Listen)
	if listenErr != nil || tls && (cfg.TLSCertFile == "" || cfg.TLSKeyFile == "") ||
		!tls && (!cfg.AllowLoopbackHTTP || !net.ParseIP(host).IsLoopback()) {
		return errors.New("listener needs TLS or explicitly enabled literal loopback")
	}
	serveToken, err := loadToken(cfg.ServeTokenFile)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	s := &server{
		lifetime: ctx, scope: cfg.Scope, serveKey: key(serveToken), session: cfg.Session,
		requestTimeout: timeout, candidateTimeout: candidateTimeout, client: client,
	}
	if cfg.ProtectedOwner != nil {
		owner, err := serviceURL(cfg.ProtectedOwner.URL, cfg.AllowLoopbackHTTP, false)
		if err != nil {
			return err
		}
		token, err := loadToken(cfg.ProtectedOwner.TokenFile)
		if err != nil {
			return err
		}
		if token == serveToken || owner.Host == cfg.Listen {
			return errors.New("protected worker requires a separate owner listener and credential")
		}
		owner.Path = "/v1/turns"
		s.protectedOwner = &servingOwner{url: owner.String(), token: token}
		return runHTTP(ctx, cancel, cfg, timeout, s)
	}
	registryToken, err := loadToken(cfg.Registry.TokenFile)
	if err != nil {
		return err
	}
	registry, err := transport.New(cfg.Registry.URL, registryToken, timeout, cfg.AllowLoopbackHTTP)
	if err != nil {
		return err
	}
	control, err := bind(ctx, cfg.Control, cfg.Scope, registry, cfg.AllowLoopbackHTTP)
	if err != nil {
		return err
	}
	if cfg.Session != nil {
		if !cfg.Session.valid() {
			return errors.New("invalid session shadow binding")
		}
		control.url = strings.TrimSuffix(control.url, "/v1/pipeline-turns") + "/v1/session-turns"
	}
	s.control = control
	if cfg.Assignment != nil {
		if len(control.guardrails) != 0 || serveToken == registryToken || serveToken == control.token || control.token == registryToken {
			return errors.New("assigned serving requires separate credentials and a pipeline without a JSON guardrail artifact")
		}
		lane, closeLane, err := openAssigned(cfg.Scope, control.pipeline, *cfg.Assignment)
		if err != nil {
			return err
		}
		defer closeLane()
		s.assigned = lane
	}
	latencyToken := ""
	if cfg.ServingLatencyTokenFile != "" {
		latencyToken, err = loadToken(cfg.ServingLatencyTokenFile)
		if err != nil {
			return err
		}
		if latencyToken == serveToken || latencyToken == control.token || latencyToken == registryToken {
			return errors.New("serving latency requires a separate write credential")
		}
		s.latency, err = newLatencyPublisher(cfg, s.client, latencyToken, timeout)
		if err != nil {
			return err
		}
	}
	if cfg.Breaker != nil {
		inspectToken, err := loadToken(cfg.InspectTokenFile)
		if err != nil {
			return err
		}
		if inspectToken == serveToken || inspectToken == control.token || inspectToken == registryToken ||
			control.token == serveToken || control.token == registryToken || serveToken == registryToken {
			return errors.New("breaker serving, registry, runtime and audit require separate credentials")
		}
		lane, closeLane, err := openBreaker(cfg, control)
		if err != nil {
			return err
		}
		defer closeLane()
		s.breaker, s.inspectKey = lane, key(inspectToken)
		s.operatorView, err = newOperatorView("breakers", nil)
		if err != nil {
			return err
		}
		if latencyToken != "" && latencyToken == inspectToken {
			return errors.New("serving latency requires a separate write credential")
		}
		if cfg.Breaker.JetStream != nil {
			stopDelivery, err := s.startBreakerDelivery(ctx, cfg, serveToken, inspectToken, control.token, registryToken, latencyToken)
			if err != nil {
				return err
			}
			defer stopDelivery()
		}
	}
	if cfg.Candidate != nil {
		view, err := newOperatorView("comparisons", cfg.TraceUIURL)
		if err != nil {
			return err
		}
		s.operatorView = view
		inspectToken, err := loadToken(cfg.InspectTokenFile)
		if err != nil {
			return err
		}
		candidate, err := bind(ctx, *cfg.Candidate, cfg.Scope, registry, cfg.AllowLoopbackHTTP)
		if err != nil {
			return err
		}
		if inspectToken == serveToken || candidate.pipeline == control.pipeline || strings.EqualFold(candidate.host, control.host) ||
			candidate.token == control.token || candidate.token == serveToken || candidate.token == inspectToken ||
			candidate.token == registryToken || control.token == serveToken || control.token == inspectToken ||
			cfg.JournalPath == "" {
			return errors.New("shadow comparison requires separate treatment bindings, credentials and a journal")
		}
		db, err := bolt.Open(cfg.JournalPath, 0600, &bolt.Options{Timeout: timeout})
		if err != nil {
			return errors.New("shadow journal unavailable")
		}
		defer db.Close()
		s.candidate, s.inspectKey, s.journal = candidate, key(inspectToken), db
		s.bucket = []byte(strings.Join([]string{cfg.Scope.OrganizationID, cfg.Scope.ProjectID, cfg.Scope.EnvironmentID}, "/"))
		if err := db.Update(func(tx *bolt.Tx) error {
			_, err := tx.CreateBucketIfNotExists(s.bucket)
			return err
		}); err != nil {
			return errors.New("shadow journal initialization failed")
		}
		s.slots = make(chan struct{}, cfg.MaxInFlight)
	}

	options := []sdktrace.TracerProviderOption{sdktrace.WithSampler(sdktrace.NeverSample())}
	if cfg.OTLPTracesURL != "" {
		u, err := serviceURL(cfg.OTLPTracesURL, cfg.AllowLoopbackHTTP, true)
		if err != nil {
			return err
		}
		exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(u.String()), otlptracehttp.WithTimeout(timeout))
		if err != nil {
			return errors.New("shadow trace exporter unavailable")
		}
		options = []sdktrace.TracerProviderOption{sdktrace.WithBatcher(exporter)}
	}
	provider := sdktrace.NewTracerProvider(options...)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_ = provider.Shutdown(ctx)
	}()
	s.tracer = provider.Tracer("thinkpixelxp/shadow")
	return runHTTP(ctx, cancel, cfg, timeout, s)
}

func runHTTP(ctx context.Context, cancel context.CancelFunc, cfg config, timeout time.Duration, s *server) error {
	listener := &http.Server{Addr: cfg.Listen, Handler: s, ReadTimeout: timeout,
		ReadHeaderTimeout: timeout, IdleTimeout: timeout, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		s.stop()
		shutdown, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if listener.Shutdown(shutdown) != nil {
			_ = listener.Close()
		}
	}()
	var err error
	if cfg.TLSCertFile != "" {
		err = listener.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
	} else {
		err = listener.ListenAndServe()
	}
	cancel()
	<-done
	s.workers.Wait()
	if !errors.Is(err, http.ErrServerClosed) {
		return errors.New("shadow listener unavailable")
	}
	return nil
}
