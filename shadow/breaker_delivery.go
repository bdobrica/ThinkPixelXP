package shadow

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	connection "thinkpixelxp/backbone/natsjs"
	"thinkpixelxp/breakers"
	breakernats "thinkpixelxp/breakers/natsjs"
)

type breakerJetStreamConfig struct {
	URL             string `json:"url"`
	CredentialsFile string `json:"credentials_file"`
	CAFile          string `json:"ca_file"`
	CertFile        string `json:"cert_file"`
	KeyFile         string `json:"key_file"`
	AllowLoopback   bool   `json:"allow_loopback"`
	DeliveryTimeout string `json:"delivery_timeout"`
	RetryInterval   string `json:"retry_interval"`
}

func (s *server) startBreakerDelivery(parent context.Context, cfg config, existingTokens ...string) (func(), error) {
	j := cfg.Breaker.JetStream
	token, err := loadToken(cfg.Breaker.ResumeTokenFile)
	if err != nil {
		return nil, err
	}
	if slices.Contains(existingTokens, token) {
		return nil, errors.New("breaker resume requires a distinct operator credential")
	}
	if j.DeliveryTimeout == "" {
		j.DeliveryTimeout = "5s"
	}
	if j.RetryInterval == "" {
		j.RetryInterval = "1s"
	}
	timeout, err := time.ParseDuration(j.DeliveryTimeout)
	interval, intervalErr := time.ParseDuration(j.RetryInterval)
	if err != nil || intervalErr != nil || timeout <= 0 || interval <= 0 {
		return nil, errors.New("invalid breaker delivery limits")
	}
	nc, err := connection.Connect(connection.ConnectionOptions{
		URL: j.URL, CredentialsFile: j.CredentialsFile, CAFile: j.CAFile, CertFile: j.CertFile,
		KeyFile: j.KeyFile, AllowLoopback: j.AllowLoopback,
	})
	if err != nil {
		return nil, err
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, errors.New("breaker JetStream unavailable")
	}
	resumeKey := key(token)
	s.resumeKey = &resumeKey
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.breaker.deliver(ctx, breakernats.Publisher{JS: js, Scope: cfg.Scope, Timeout: timeout}, timeout, interval)
	}()
	return func() {
		cancel()
		<-done
		nc.Close()
	}, nil
}

func (b *breakerLane) deliver(ctx context.Context, sink breakers.Sink, timeout, interval time.Duration) {
	for {
		request, cancel := context.WithTimeout(ctx, timeout)
		err := b.engine.Drain(request, sink, b)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			select {
			case <-ctx.Done():
				return
			case <-b.engine.DeliveryReady():
			}
			continue
		}
		log.Print("breaker delivery unavailable; retained for retry")
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
