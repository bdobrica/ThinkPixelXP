package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"thinkpixelxp/backbone"
	"thinkpixelxp/backbone/natsjs"
	cp "thinkpixelxp/controlplane"
	xp "thinkpixelxp/sdk/go/assignment"
)

func run() error {
	if len(os.Args) != 2 {
		return errors.New("usage: xp-events provision|serve|consume")
	}
	mode := os.Args[1]
	if mode != "provision" && mode != "serve" && mode != "consume" {
		return errors.New("unknown command")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	scope := xp.Scope{OrganizationID: os.Getenv("XP_ORGANIZATION_ID"), ProjectID: os.Getenv("XP_PROJECT_ID"), EnvironmentID: os.Getenv("XP_ENVIRONMENT_ID")}
	if !backbone.ValidScope(scope) {
		return errors.New("valid explicit scope required")
	}
	local := os.Getenv("XP_ALLOW_LOOPBACK_NATS") == "1"
	nc, err := natsjs.Connect(natsjs.ConnectionOptions{URL: os.Getenv("XP_NATS_URL"), CredentialsFile: os.Getenv("XP_NATS_CREDENTIALS_FILE"), CAFile: os.Getenv("XP_NATS_CA_FILE"), CertFile: os.Getenv("XP_NATS_CERT_FILE"), KeyFile: os.Getenv("XP_NATS_KEY_FILE"), AllowLoopback: local})
	if err != nil {
		return err
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return backbone.ErrUnavailable
	}
	consumer := os.Getenv("XP_NATS_CONSUMER")
	if consumer == "" {
		consumer = "xp_ingest_v1"
	}
	if mode == "provision" {
		replicas := 3
		if local {
			replicas = 1
		}
		maxBytes := int64(1 << 30)
		if value := os.Getenv("XP_STREAM_MAX_BYTES"); value != "" {
			maxBytes, err = strconv.ParseInt(value, 10, 64)
			if err != nil {
				return backbone.ErrInvalid
			}
		}
		request, stop := context.WithTimeout(ctx, 15*time.Second)
		defer stop()
		if err = natsjs.Provision(request, js, scope, replicas, maxBytes); err != nil {
			return err
		}
		_, err = natsjs.CreateConsumer(request, js, scope, consumer)
		return err
	}
	path := os.Getenv("XP_EVENT_STORE")
	if path == "" {
		return errors.New("XP_EVENT_STORE is required")
	}
	role, limits := "inbox", backbone.InboxLimits()
	if mode == "serve" {
		role, limits = "outbox", backbone.SpoolLimits()
	}
	store, err := backbone.Open(path, scope, role, limits)
	if err != nil {
		return err
	}
	defer store.Close()
	report := func(error) { log.Print("evidence delivery unavailable; retained for retry") }
	if mode == "consume" {
		request, stop := context.WithTimeout(ctx, 15*time.Second)
		c, e := natsjs.BindConsumer(request, js, scope, consumer)
		stop()
		if e != nil {
			return backbone.ErrUnavailable
		}
		return natsjs.RunConsumer(ctx, c, store, report)
	}
	data, err := os.ReadFile(os.Getenv("XP_CREDENTIALS_FILE"))
	if err != nil {
		return errors.New("credentials file unavailable")
	}
	var credentials []struct {
		Token string `json:"token"`
		cp.Principal
	}
	if json.Unmarshal(data, &credentials) != nil || len(credentials) == 0 {
		return errors.New("invalid credential configuration")
	}
	tokens := cp.Tokens{}
	for _, c := range credentials {
		if len(c.Token) < 32 || !cp.ValidID(c.ActorID) || c.Scope != scope || !c.Write {
			return errors.New("invalid credential configuration")
		}
		key := sha256.Sum256([]byte(c.Token))
		if _, ok := tokens[key]; ok {
			return errors.New("duplicate credential")
		}
		tokens[key] = c.Principal
	}
	address := os.Getenv("XP_EVENT_LISTEN")
	if address == "" {
		address = "127.0.0.1:8081"
	}
	allowHTTP := os.Getenv("XP_ALLOW_LOOPBACK_HTTP") == "1"
	cert, key := os.Getenv("XP_TLS_CERT_FILE"), os.Getenv("XP_TLS_KEY_FILE")
	if allowHTTP {
		host, _, e := net.SplitHostPort(address)
		if e != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
			return errors.New("development HTTP must bind a loopback IP")
		}
	} else if cert == "" || key == "" {
		return errors.New("TLS certificate and key required")
	}
	server := &http.Server{Addr: address, Handler: backbone.Handler{Scope: scope, Auth: tokens, Outbox: store}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		_ = backbone.RunPublisher(ctx, store, natsjs.Publisher{JS: js, Scope: scope}, report)
	}()
	go func() {
		defer workers.Done()
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_ = server.Shutdown(shutdown)
	}()
	if allowHTTP {
		err = server.ListenAndServe()
	} else {
		err = server.ListenAndServeTLS(cert, key)
	}
	cancel()
	workers.Wait()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.New("event server stopped unexpectedly")
	}
	return nil
}
func main() {
	if err := run(); err != nil && !errors.Is(err, context.Canceled) {
		log.Print(err)
		os.Exit(1)
	}
}
