// xp-offline-thinkpixel serves governed XP trials or a stateless turn profile.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	bolt "go.etcd.io/bbolt"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"thinkpixelxp/offline/thinkpixel"
	"thinkpixelxp/offline/transport"
	xp "thinkpixelxp/sdk/go/assignment"
)

type endpoint struct {
	URL       string `json:"url"`
	TokenFile string `json:"token_file"`
}

type pipelineTurn struct {
	Purpose            string                      `json:"purpose"`
	MaxCostMicros      uint64                      `json:"max_cost_micros"`
	Timeout            string                      `json:"timeout"`
	WorkspaceWriteFile string                      `json:"workspace_write_file"`
	Fallback           *thinkpixel.FallbackRoutes  `json:"fallback"`
	ToolDiagnostics    *thinkpixel.ToolDiagnostics `json:"tool_diagnostics"`
	Breaker            *struct {
		XPURL            string `json:"xp_url"`
		GatewayTokenFile string `json:"gateway_token_file"`
		RuntimeTenantID  string `json:"runtime_tenant_id"`
	} `json:"breaker"`
}

type config struct {
	Scope           xp.Scope `json:"scope"`
	CallerTokenFile string   `json:"caller_token_file"`
	Registry        endpoint `json:"registry"`
	Governance      endpoint `json:"governance"`
	Pipelines       []struct {
		thinkpixel.Binding
		Runtime endpoint `json:"runtime"`
	} `json:"pipelines"`
	JournalPath       string        `json:"journal_path"`
	Listen            string        `json:"listen"`
	TLSCertFile       string        `json:"tls_cert_file"`
	TLSKeyFile        string        `json:"tls_key_file"`
	AllowLoopbackHTTP bool          `json:"allow_loopback_http"`
	PollInterval      string        `json:"poll_interval"`
	RequestTimeout    string        `json:"request_timeout"`
	CleanupTimeout    string        `json:"cleanup_timeout"`
	PipelineTurn      *pipelineTurn `json:"pipeline_turn"`
}

func read(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("configuration file unavailable")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("configuration needs a regular file")
	}
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(body)) > limit {
		return nil, errors.New("configuration file unreadable or oversized")
	}
	return body, nil
}

func token(path string) (string, error) {
	body, err := read(path, 8192)
	if err != nil {
		return "", err
	}
	defer clear(body)
	return strings.TrimSpace(string(body)), nil
}

func (e endpoint) open(allow bool) (*thinkpixel.Service, error) {
	auth, err := token(e.TokenFile)
	if err != nil {
		return nil, err
	}
	return thinkpixel.NewService(e.URL, auth, allow)
}

func run(ctx context.Context) error {
	body, err := read(os.Getenv("XP_THINKPIXEL_OFFLINE_CONFIG"), 1<<20)
	if err != nil {
		return err
	}
	var cfg config
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cfg) != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.New("invalid adapter configuration")
	}
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:8082"
	}
	if cfg.PollInterval == "" {
		cfg.PollInterval = "500ms"
	}
	if cfg.RequestTimeout == "" {
		cfg.RequestTimeout = "30s"
	}
	if cfg.CleanupTimeout == "" {
		cfg.CleanupTimeout = "10s"
	}
	poll, pollErr := time.ParseDuration(cfg.PollInterval)
	timeout, timeoutErr := time.ParseDuration(cfg.RequestTimeout)
	cleanup, cleanupErr := time.ParseDuration(cfg.CleanupTimeout)
	if pollErr != nil || timeoutErr != nil || cleanupErr != nil || poll <= 0 || timeout <= 0 || cleanup <= 0 || cfg.JournalPath == "" {
		return errors.New("invalid adapter timeout or journal configuration")
	}
	if cfg.AllowLoopbackHTTP {
		host, _, err := net.SplitHostPort(cfg.Listen)
		if err != nil || !net.ParseIP(host).IsLoopback() {
			return errors.New("plaintext adapter listener must use a loopback IP")
		}
	} else if cfg.TLSCertFile == "" || cfg.TLSKeyFile == "" {
		return errors.New("adapter TLS certificate and key required")
	}
	registryToken, err := token(cfg.Registry.TokenFile)
	if err != nil {
		return err
	}
	registry, err := transport.New(cfg.Registry.URL, registryToken, timeout, cfg.AllowLoopbackHTTP)
	if err != nil {
		return err
	}
	governance, err := cfg.Governance.open(cfg.AllowLoopbackHTTP)
	if err != nil {
		return err
	}
	caller, err := token(cfg.CallerTokenFile)
	if err != nil {
		return err
	}
	var bindings []thinkpixel.Binding
	for _, p := range cfg.Pipelines {
		p.Binding.Runtime, err = p.Runtime.open(cfg.AllowLoopbackHTTP)
		if err != nil {
			return err
		}
		bindings = append(bindings, p.Binding)
	}
	journal, err := bolt.Open(cfg.JournalPath, 0600, &bolt.Options{Timeout: timeout})
	if err != nil {
		return errors.New("adapter journal unavailable")
	}
	defer journal.Close()
	options := thinkpixel.Options{
		Scope: cfg.Scope, Token: caller, Bindings: bindings, Governance: governance, Registry: registry,
		DB: journal, PollInterval: poll, CleanupTimeout: cleanup,
	}
	var handler http.Handler
	if cfg.PipelineTurn == nil {
		handler, err = thinkpixel.New(options)
	} else {
		turn := *cfg.PipelineTurn
		turnTimeout := 2 * time.Minute
		if turn.Timeout != "" {
			turnTimeout, err = time.ParseDuration(turn.Timeout)
			if err != nil {
				return errors.New("invalid governed turn timeout")
			}
		}
		provider, providerErr := traceProvider(ctx, timeout)
		if providerErr != nil {
			return providerErr
		}
		defer func() {
			shutdown, cancel := context.WithTimeout(context.Background(), cleanup)
			defer cancel()
			_ = provider.Shutdown(shutdown)
		}()
		turnOptions := thinkpixel.TurnOptions{
			Purpose: turn.Purpose, MaxCost: turn.MaxCostMicros, Timeout: turnTimeout,
			Tracer:             provider.Tracer("thinkpixelxp/thinkpixel-turn"),
			WorkspaceWriteFile: turn.WorkspaceWriteFile,
			Fallback:           turn.Fallback,
			ToolDiagnostics:    turn.ToolDiagnostics,
		}
		if b := turn.Breaker; b != nil {
			xpGate, err := thinkpixel.NewService(b.XPURL, caller, cfg.AllowLoopbackHTTP)
			if err != nil {
				return err
			}
			gateway, err := token(b.GatewayTokenFile)
			if err != nil {
				return err
			}
			turnOptions.Breaker = &thinkpixel.TurnBreaker{XP: xpGate, GatewayToken: gateway, RuntimeTenant: b.RuntimeTenantID}
		}
		handler, err = thinkpixel.NewTurn(options, turnOptions)
	}
	if err != nil {
		return err
	}
	server := &http.Server{Addr: cfg.Listen, Handler: handler, ReadTimeout: timeout, ReadHeaderTimeout: timeout,
		IdleTimeout: timeout, MaxHeaderBytes: 16 << 10, BaseContext: func(net.Listener) context.Context { return ctx }}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), cleanup)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	if cfg.AllowLoopbackHTTP {
		err = server.ListenAndServe()
	} else {
		err = server.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
	}
	if errors.Is(err, http.ErrServerClosed) {
		<-shutdownDone
		return nil
	}
	return errors.New("adapter listener unavailable")
}

func traceProvider(ctx context.Context, timeout time.Duration) (*sdktrace.TracerProvider, error) {
	if os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") == "" && os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.NeverSample())), nil
	}
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithTimeout(timeout))
	if err != nil {
		return nil, errors.New("governed turn trace exporter unavailable")
	}
	return sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter)), nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}
