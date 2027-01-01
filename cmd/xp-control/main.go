package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/controlplane/postgres"
	"thinkpixelxp/objectstore/artifacts"
	"time"
)

func run() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	connect, stop := context.WithTimeout(ctx, 10*time.Second)
	repo, err := postgres.Open(connect, os.Getenv("XP_DATABASE_URL"))
	stop()
	if err != nil {
		return errors.New("database connection failed")
	}
	defer repo.DB.Close()
	if len(os.Args) == 2 && os.Args[1] == "migrate" {
		if repo.Migrate(ctx) != nil {
			return errors.New("migration failed")
		}
		return nil
	}
	if len(os.Args) != 1 {
		return errors.New("usage: xp-control [migrate]")
	}
	data, err := os.ReadFile(os.Getenv("XP_CREDENTIALS_FILE"))
	if err != nil {
		return errors.New("credentials file unavailable")
	}
	var credentials []struct {
		Token               string `json:"token"`
		ServingLatencyWrite bool   `json:"serving_latency_write"`
		cp.Principal
	}
	if json.Unmarshal(data, &credentials) != nil || len(credentials) == 0 {
		return errors.New("invalid credentials file")
	}
	tokens, latencyWriters := cp.Tokens{}, cp.Tokens{}
	for _, c := range credentials {
		if len(c.Token) < 32 || !cp.ValidID(c.ActorID) || !cp.ValidScope(c.Scope) {
			return errors.New("invalid credential configuration")
		}
		key := sha256.Sum256([]byte(c.Token))
		if tokens[key].ActorID != "" || latencyWriters[key].ActorID != "" {
			return errors.New("duplicate credential")
		}
		if c.ServingLatencyWrite {
			if c.Write {
				return errors.New("serving latency credential must be dedicated")
			}
			c.Principal.Write = true
			latencyWriters[key] = c.Principal
		} else {
			tokens[key] = c.Principal
		}
	}
	resolver, err := artifacts.FromEnvironment()
	if err != nil {
		return errors.New("artifact backend configuration invalid")
	}
	handler := cp.Handler{Service: &cp.Service{Repository: repo, Artifacts: resolver}, Auth: tokens, LatencyWriters: latencyWriters}
	loopback := os.Getenv("XP_ALLOW_LOOPBACK_HTTP") == "1"
	if raw := os.Getenv("XP_SERVING_TRACE_UI_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" ||
			u.Fragment != "" || u.RawPath != "" || u.Scheme != "https" &&
			!(u.Scheme == "http" && loopback && net.ParseIP(u.Hostname()).IsLoopback()) {
			return errors.New("XP_SERVING_TRACE_UI_URL requires a Jaeger HTTPS base URL or explicitly allowed literal loopback HTTP")
		}
		handler.TraceUIURL = u.String()
	}
	planFile, projectionFile := os.Getenv("XP_ANALYSIS_PLAN_FILE"), os.Getenv("XP_ANALYSIS_PROJECTION_FILE")
	if planFile != "" || projectionFile != "" {
		if planFile == "" || projectionFile == "" {
			return errors.New("analysis preview requires both plan and projection files")
		}
		prepare, done := context.WithTimeout(ctx, 2*time.Minute)
		handler.Preview, err = cp.LoadAnalysisPreview(prepare, planFile, projectionFile)
		done()
		if err != nil {
			return err
		}
	}
	address := os.Getenv("XP_LISTEN")
	if address == "" {
		address = "127.0.0.1:8080"
	}
	server := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	go func() {
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
	}()
	if loopback {
		host, _, e := net.SplitHostPort(address)
		if e != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
			return errors.New("development HTTP must bind a loopback IP")
		}
		err = server.ListenAndServe()
	} else {
		cert, key := os.Getenv("XP_TLS_CERT_FILE"), os.Getenv("XP_TLS_KEY_FILE")
		if cert == "" || key == "" {
			return errors.New("TLS certificate and key required")
		}
		err = server.ListenAndServeTLS(cert, key)
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.New("server stopped unexpectedly")
	}
	return nil
}
func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
