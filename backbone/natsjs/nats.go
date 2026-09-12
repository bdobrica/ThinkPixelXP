// Package natsjs adapts the evidence ports to NATS JetStream.
package natsjs

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"thinkpixelxp/backbone"
	xp "thinkpixelxp/sdk/go/assignment"
)

type ConnectionOptions struct {
	URL, CredentialsFile, CAFile, CertFile, KeyFile string
	AllowLoopback                                   bool
}

// Connect keeps credentials outside URLs and evidence. Only configured servers
// are trusted; discovered URLs are ignored. Disconnected publishing is not buffered
// in memory because the application outbox owns reliable delivery.
func Connect(o ConnectionOptions) (*nats.Conn, error) {
	u, err := url.Parse(o.URL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return nil, backbone.ErrInvalid
	}
	if u.Scheme != "tls" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "nats" || !o.AllowLoopback || ip == nil || !ip.IsLoopback() {
			return nil, backbone.ErrInvalid
		}
	}
	opts := []nats.Option{nats.Name("thinkpixel-xp-evidence"), nats.Timeout(3 * time.Second), nats.MaxReconnects(-1), nats.ReconnectWait(time.Second), nats.ReconnectBufSize(0), nats.RetryOnFailedConnect(true), nats.IgnoreDiscoveredServers()}
	if u.Scheme == "tls" {
		opts = append(opts, nats.Secure(&tls.Config{MinVersion: tls.VersionTLS12}))
	}
	if o.CAFile != "" {
		opts = append(opts, nats.RootCAs(o.CAFile))
	}
	if o.CertFile != "" || o.KeyFile != "" {
		if o.CertFile == "" || o.KeyFile == "" {
			return nil, backbone.ErrInvalid
		}
		opts = append(opts, nats.ClientCert(o.CertFile, o.KeyFile))
	}
	if o.CredentialsFile != "" {
		opts = append(opts, nats.UserCredentials(o.CredentialsFile))
	}
	if u.Scheme == "tls" && o.CredentialsFile == "" && o.CertFile == "" {
		return nil, backbone.ErrInvalid
	}
	nc, err := nats.Connect(o.URL, opts...)
	if err != nil {
		return nil, backbone.ErrUnavailable
	}
	return nc, nil
}

func StreamConfig(scope xp.Scope, replicas int, maxBytes int64) jetstream.StreamConfig {
	return jetstream.StreamConfig{Name: backbone.StreamName(scope), Subjects: backbone.Subjects(scope), Retention: jetstream.LimitsPolicy, Storage: jetstream.FileStorage, Replicas: replicas, MaxBytes: maxBytes, MaxMsgs: -1, MaxMsgsPerSubject: -1, MaxConsumers: 32, MaxMsgSize: backbone.MaxEventBytes + 4096, Discard: jetstream.DiscardNew, MaxAge: 0, Duplicates: 2 * time.Minute, DenyDelete: true, DenyPurge: true}
}

// Provision creates but never silently updates a stream with incompatible limits
// or expiry. Only administrative credentials should have this API permission.
func Provision(ctx context.Context, js jetstream.JetStream, scope xp.Scope, replicas int, maxBytes int64) error {
	if !backbone.ValidScope(scope) || (replicas != 1 && replicas != 3) || maxBytes < backbone.MaxEventBytes+4096 {
		return backbone.ErrInvalid
	}
	want := StreamConfig(scope, replicas, maxBytes)
	s, err := js.CreateStream(ctx, want)
	if err != nil {
		return backbone.ErrUnavailable
	}
	info, err := s.Info(ctx)
	if err != nil {
		return backbone.ErrUnavailable
	}
	got := info.Config
	slices.Sort(got.Subjects)
	slices.Sort(want.Subjects)
	if !slices.Equal(got.Subjects, want.Subjects) || got.Retention != want.Retention || got.Storage != want.Storage || got.Replicas != replicas || got.MaxBytes != maxBytes || got.Discard != jetstream.DiscardNew || got.MaxAge != 0 || got.MaxMsgs != -1 || got.MaxMsgsPerSubject != -1 || got.MaxMsgSize != want.MaxMsgSize || got.NoAck || !got.DenyDelete || !got.DenyPurge || got.AllowRollup || got.AllowMsgTTL || got.SubjectTransform != nil || got.Mirror != nil || len(got.Sources) > 0 {
		return backbone.ErrInvalid
	}
	return nil
}

type Publisher struct {
	JS    jetstream.JetStream
	Scope xp.Scope
}

func (p Publisher) Publish(ctx context.Context, e backbone.Event) error {
	// Revalidate to reject the zero value and any mismatch with authorized routing.
	v, err := backbone.Parse(e.Bytes())
	if err != nil {
		return err
	}
	if !strings.HasPrefix(v.Subject(), backbone.Prefix(p.Scope)+".") {
		return backbone.ErrScope
	}
	request, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ack, err := p.JS.Publish(request, v.Subject(), v.Bytes(), jetstream.WithMsgID(v.MessageID()), jetstream.WithExpectStream(backbone.StreamName(p.Scope)), jetstream.WithRetryAttempts(0))
	if err != nil || ack.Stream != backbone.StreamName(p.Scope) {
		return backbone.ErrUnavailable
	}
	return nil
}

func ConsumerConfig(scope xp.Scope, name string) jetstream.ConsumerConfig {
	return jetstream.ConsumerConfig{Durable: name, AckPolicy: jetstream.AckExplicitPolicy, DeliverPolicy: jetstream.DeliverAllPolicy, ReplayPolicy: jetstream.ReplayInstantPolicy, FilterSubject: backbone.Prefix(scope) + ".*", AckWait: 30 * time.Second, MaxDeliver: -1, MaxAckPending: 128, MaxWaiting: 16, MaxRequestBatch: 1, MaxRequestExpires: 5 * time.Second}
}
func CreateConsumer(ctx context.Context, js jetstream.JetStream, scope xp.Scope, name string) (jetstream.Consumer, error) {
	if !backbone.ValidScope(scope) || name == "" || len(name) > 64 || strings.Trim(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		return nil, backbone.ErrInvalid
	}
	c, err := js.CreateConsumer(ctx, backbone.StreamName(scope), ConsumerConfig(scope, name))
	if err != nil {
		return nil, backbone.ErrUnavailable
	}
	return validateConsumer(ctx, c, scope, name)
}

// BindConsumer refuses an incompatible durable before any delivery can be
// automatically acknowledged by an unsafe externally configured consumer.
func BindConsumer(ctx context.Context, js jetstream.JetStream, scope xp.Scope, name string) (jetstream.Consumer, error) {
	if !backbone.ValidScope(scope) {
		return nil, backbone.ErrInvalid
	}
	c, err := js.Consumer(ctx, backbone.StreamName(scope), name)
	if err != nil {
		return nil, backbone.ErrUnavailable
	}
	return validateConsumer(ctx, c, scope, name)
}

func validateConsumer(ctx context.Context, c jetstream.Consumer, scope xp.Scope, name string) (jetstream.Consumer, error) {
	info, err := c.Info(ctx)
	if err != nil {
		return nil, backbone.ErrUnavailable
	}
	cfg := info.Config
	if cfg.Durable != name || cfg.AckPolicy != jetstream.AckExplicitPolicy || cfg.DeliverPolicy != jetstream.DeliverAllPolicy || cfg.FilterSubject != backbone.Prefix(scope)+".*" || len(cfg.FilterSubjects) != 0 || cfg.MaxDeliver != -1 || cfg.InactiveThreshold != 0 || cfg.MemoryStorage || cfg.AckWait != 30*time.Second || cfg.MaxAckPending != 128 || cfg.HeadersOnly {
		return nil, backbone.ErrInvalid
	}
	return c, nil
}

// Process commits (or quarantines) before a confirmed ACK. Transient sink failure
// leaves the delivery pending for normal redelivery; no poison event is discarded.
func Process(ctx context.Context, msg jetstream.Msg, sink backbone.Inbox) error {
	err := sink.Accept(ctx, msg.Subject(), msg.Data())
	if err != nil {
		reason := ""
		switch {
		case errors.Is(err, backbone.ErrInvalid):
			reason = "invalid"
		case errors.Is(err, backbone.ErrConflict):
			reason = "conflict"
		case errors.Is(err, backbone.ErrScope):
			reason = "scope"
		default:
			return err
		}
		if err = sink.Quarantine(ctx, msg.Subject(), msg.Data(), reason); err != nil {
			return err
		}
	}
	ack, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if msg.DoubleAck(ack) != nil {
		return backbone.ErrUnavailable
	}
	return nil
}

// RunConsumer fetches bounded messages; shutdown waits at most one second for a
// pending fetch. Restart with the same durable name and the same retained inbox.
func RunConsumer(ctx context.Context, c jetstream.Consumer, sink backbone.Inbox, onError func(error)) error {
	for ctx.Err() == nil {
		msg, err := c.Next(jetstream.FetchMaxWait(time.Second))
		if errors.Is(err, nats.ErrTimeout) {
			continue
		}
		if err == nil {
			err = Process(ctx, msg, sink)
		}
		if err != nil && ctx.Err() == nil {
			if onError != nil {
				onError(backbone.ErrUnavailable)
			}
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
			case <-timer.C:
			}
		}
	}
	return ctx.Err()
}
