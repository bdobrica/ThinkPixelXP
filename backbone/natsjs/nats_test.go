package natsjs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"thinkpixelxp/backbone"
	xp "thinkpixelxp/sdk/go/assignment"
)

func TestConnectionSafety(t *testing.T) {
	for _, raw := range []string{"nats://example.com:4222", "nats://localhost:4222", "nats://127.0.0.1:4222?token=secret", "nats://user:secret@127.0.0.1:4222", "http://127.0.0.1:4222", "nats://127.0.0.1:4222/path"} {
		if c, e := Connect(ConnectionOptions{URL: raw, AllowLoopback: true}); e == nil {
			c.Close()
			t.Fatal("unsafe URL accepted")
		}
	}
	if c, e := Connect(ConnectionOptions{URL: "nats://127.0.0.1:4222"}); e == nil {
		c.Close()
		t.Fatal("implicit plaintext accepted")
	}
	if c, e := Connect(ConnectionOptions{URL: "tls://example.com:4222"}); e == nil {
		c.Close()
		t.Fatal("missing external credentials accepted")
	}
}

func TestJetStreamBackbone(t *testing.T) {
	raw := os.Getenv("XP_TEST_NATS_URL")
	if raw == "" {
		t.Skip("use make verify-nats for a disposable real server")
	}
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "nats" || u.User != nil || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
		t.Fatal("test requires a dedicated loopback server")
	}
	var nc *nats.Conn
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		nc, e = nats.Connect(raw, nats.NoReconnect(), nats.Timeout(time.Second))
		if e == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if e != nil {
		t.Fatal("test server unavailable")
	}
	defer nc.Close()
	js, e := jetstream.New(nc)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	unique := make([]byte, 8)
	if _, e = rand.Read(unique); e != nil {
		t.Fatal(e)
	}
	scope := xp.Scope{OrganizationID: "xp-test-" + hex.EncodeToString(unique), ProjectID: "project.with.dots", EnvironmentID: "test"}
	if e = Provision(ctx, js, scope, 1, 1<<20); e != nil {
		t.Fatal(e)
	}
	if e = Provision(ctx, js, scope, 1, 1<<20); e != nil {
		t.Fatal("idempotent provisioning", e)
	}
	consumer, e := CreateConsumer(ctx, js, scope, "test_inbox")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CreateConsumer(ctx, js, scope, "test_inbox"); e != nil {
		t.Fatal("idempotent consumer", e)
	}
	path := filepath.Join(t.TempDir(), "inbox.db")
	inbox, e := backbone.Open(path, scope, "inbox", backbone.InboxLimits())
	if e != nil {
		t.Fatal(e)
	}
	defer func() { inbox.Close() }()
	publisher := Publisher{JS: js, Scope: scope}
	fixture := func(kind string, change func(map[string]any)) []byte {
		t.Helper()
		b, e := os.ReadFile("../../contracts/v1/examples/" + kind + ".json")
		if e != nil {
			t.Fatal(e)
		}
		var d map[string]any
		if e = json.Unmarshal(b, &d); e != nil {
			t.Fatal(e)
		}
		d["scope"] = scope
		if change != nil {
			change(d)
		}
		b, e = json.Marshal(d)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	publish := func(body []byte) {
		t.Helper()
		event, e := backbone.Parse(body)
		if e != nil {
			t.Fatal(e)
		}
		if e = publisher.Publish(ctx, event); e != nil {
			t.Fatal(e)
		}
	}
	next := func() jetstream.Msg {
		t.Helper()
		msg, e := consumer.Next(jetstream.FetchMaxWait(2 * time.Second))
		if e != nil {
			t.Fatal(e)
		}
		return msg
	}
	consume := func() {
		t.Helper()
		if e := Process(ctx, next(), inbox); e != nil {
			t.Fatal(e)
		}
	}
	outcome := fixture("outcome", nil)
	assignment := fixture("assignment", nil)
	t.Run("out_of_order_and_delayed_outcome", func(t *testing.T) {
		publish(outcome)
		consume()
		r, ok, e := inbox.Get("event-outcome")
		if e != nil || !ok || !bytes.Equal(r.Body, outcome) {
			t.Fatal("unresolved reference was not retained")
		}
		if _, ok, _ := inbox.Get("event-assignment"); ok {
			t.Fatal("fabricated assignment")
		}
		publish(assignment)
		consume()
		for _, kind := range []string{"exposure", "feedback", "evaluation"} {
			publish(fixture(kind, nil))
			consume()
		}
		delayed := fixture("outcome", func(d map[string]any) { d["event_id"] = "event-delayed"; d["occurred_at"] = "2026-12-31T23:59:59Z" })
		publish(delayed)
		consume()
		r, ok, e = inbox.Get("event-delayed")
		if e != nil || !ok || !bytes.Equal(r.Body, delayed) || r.ReceivedAt.IsZero() {
			t.Fatal("event time or trace-free delayed fact lost")
		}
		stats, _ := inbox.Stats()
		if stats.Identities != 6 {
			t.Fatal(stats)
		}
	})
	t.Run("broker_and_consumer_deduplication", func(t *testing.T) {
		stream, e := js.Stream(ctx, backbone.StreamName(scope))
		if e != nil {
			t.Fatal(e)
		}
		before, _ := stream.Info(ctx)
		publish(assignment)
		after, _ := stream.Info(ctx)
		if after.State.Msgs != before.State.Msgs {
			t.Fatal("broker retry not deduplicated")
		}
		// Omitting transport ID simulates a retry outside the broker dedup window.
		event, _ := backbone.Parse(assignment)
		if _, e = js.Publish(ctx, event.Subject(), assignment); e != nil {
			t.Fatal(e)
		}
		msg := next()
		if e = inbox.Accept(ctx, msg.Subject(), msg.Data()); e != nil {
			t.Fatal(e)
		}
		// Crash after commit and before ACK: force redelivery, then reopen the inbox.
		if e = msg.Nak(); e != nil {
			t.Fatal(e)
		}
		inbox.Close()
		inbox, e = backbone.Open(path, scope, "inbox", backbone.InboxLimits())
		if e != nil {
			t.Fatal(e)
		}
		msg = next()
		metadata, e := msg.Metadata()
		if e != nil || metadata.NumDelivered < 2 {
			t.Fatal("no real redelivery", e)
		}
		if e = Process(ctx, msg, inbox); e != nil {
			t.Fatal(e)
		}
		stats, _ := inbox.Stats()
		if stats.Identities != 6 {
			t.Fatal("duplicate effect", stats)
		}
	})
	t.Run("conflicting_and_invalid_deliveries", func(t *testing.T) {
		conflict := fixture("assignment", func(d map[string]any) { d["payload"].(map[string]any)["variant_id"] = "B" })
		publish(conflict)
		consume()
		conflict = fixture("assignment", func(d map[string]any) {
			d["event_id"] = "different-event"
			d["payload"].(map[string]any)["variant_id"] = "B"
		})
		publish(conflict)
		consume()
		if _, e = js.Publish(ctx, backbone.Prefix(scope)+".assignment", []byte(`{"schema_version":"2.0.0"}`)); e != nil {
			t.Fatal(e)
		}
		consume()
		foreign := fixture("feedback", func(d map[string]any) { other := scope; other.EnvironmentID = "foreign"; d["scope"] = other })
		if _, e = js.Publish(ctx, backbone.Prefix(scope)+".feedback", foreign); e != nil {
			t.Fatal(e)
		}
		consume()
		stats, _ := inbox.Stats()
		if stats.Quarantined != 4 || stats.Identities != 6 {
			t.Fatal(stats)
		}
		r, _, _ := inbox.Get("event-assignment")
		if !bytes.Equal(r.Body, assignment) {
			t.Fatal("conflict replaced original")
		}
	})
	t.Run("durable_restart_and_independent_replay", func(t *testing.T) {
		bound, e := js.Consumer(ctx, backbone.StreamName(scope), "test_inbox")
		if e != nil {
			t.Fatal(e)
		}
		info, e := bound.Info(ctx)
		if e != nil || info.NumAckPending != 0 {
			t.Fatal("uncommitted ACK state", e)
		}
		replay, e := CreateConsumer(ctx, js, scope, "replay_inbox")
		if e != nil {
			t.Fatal(e)
		}
		for range 11 {
			msg, e := replay.Next(jetstream.FetchMaxWait(2 * time.Second))
			if e != nil {
				t.Fatal(e)
			}
			if e = Process(ctx, msg, inbox); e != nil {
				t.Fatal(e)
			}
		}
		stats, _ := inbox.Stats()
		if stats.Identities != 6 || stats.Quarantined != 4 {
			t.Fatal(stats)
		}
	})
	t.Run("sink_failure_leaves_unacknowledged", func(t *testing.T) {
		publish(fixture("feedback", func(d map[string]any) { d["event_id"] = "sink-retry" }))
		msg := next()
		if e = Process(ctx, msg, unavailableInbox{}); !errors.Is(e, backbone.ErrUnavailable) {
			t.Fatal(e)
		}
		info, e := consumer.Info(ctx)
		if e != nil || info.NumAckPending != 1 {
			t.Fatal("failed sink ACKed", e)
		}
		if e = msg.Nak(); e != nil {
			t.Fatal(e)
		}
		consume()
	})
	t.Run("durable_spool_transport_failure_and_recovery", func(t *testing.T) {
		spoolPath := filepath.Join(t.TempDir(), "outbox.db")
		spool, err := backbone.Open(spoolPath, scope, "outbox", backbone.SpoolLimits())
		if err != nil {
			t.Fatal(err)
		}
		body := fixture("feedback", func(d map[string]any) { d["event_id"] = "outbox-retry" })
		if err = spool.Enqueue(ctx, body); err != nil {
			t.Fatal(err)
		}
		closed, err := nats.Connect(raw, nats.NoReconnect())
		if err != nil {
			t.Fatal(err)
		}
		closedJS, err := jetstream.New(closed)
		if err != nil {
			closed.Close()
			t.Fatal(err)
		}
		closed.Close()
		if err = spool.Flush(ctx, Publisher{JS: closedJS, Scope: scope}, 1); !errors.Is(err, backbone.ErrUnavailable) {
			t.Fatal(err)
		}
		spool.Close()
		spool, err = backbone.Open(spoolPath, scope, "outbox", backbone.SpoolLimits())
		if err != nil {
			t.Fatal(err)
		}
		defer spool.Close()
		if err = spool.Flush(ctx, publisher, 1); err != nil {
			t.Fatal(err)
		}
		consume()
		r, ok, err := inbox.Get("outbox-retry")
		if err != nil || !ok || !bytes.Equal(r.Body, body) {
			t.Fatal("spooled evidence lost", err)
		}
		stats, _ := spool.Stats()
		if stats.Records != 0 || stats.Identities != 1 {
			t.Fatal(stats)
		}
	})
	t.Run("discard_new_preserves_existing_evidence", func(t *testing.T) {
		limited := scope
		limited.EnvironmentID = "full"
		if e = Provision(ctx, js, limited, 1, backbone.MaxEventBytes+4096); e != nil {
			t.Fatal(e)
		}
		subject := backbone.Prefix(limited) + ".feedback"
		body := bytes.Repeat([]byte("x"), backbone.MaxEventBytes)
		if _, e = js.Publish(ctx, subject, body); e != nil {
			t.Fatal(e)
		}
		if _, e = js.Publish(ctx, subject, body); e == nil {
			t.Fatal("capacity should reject new evidence")
		}
		stream, e := js.Stream(ctx, backbone.StreamName(limited))
		if e != nil {
			t.Fatal(e)
		}
		info, e := stream.Info(ctx)
		if e != nil || info.State.Msgs != 1 || info.State.FirstSeq != 1 {
			t.Fatal("old evidence evicted", e)
		}
		if e = stream.Purge(ctx); e == nil {
			t.Fatal("purge should be denied")
		}
		if e = stream.DeleteMsg(ctx, 1); e == nil {
			t.Fatal("delete should be denied")
		}
		if e = Provision(ctx, js, limited, 1, 2<<20); e == nil {
			t.Fatal("silently changed existing retention config")
		}
	})
	t.Run("unsafe_consumer_configuration_rejected", func(t *testing.T) {
		if _, err := BindConsumer(ctx, js, scope, "test_inbox"); err != nil {
			t.Fatal(err)
		}
		cfg := ConsumerConfig(scope, "unsafe_consumer")
		cfg.AckPolicy = jetstream.AckNonePolicy
		if _, err := js.CreateConsumer(ctx, backbone.StreamName(scope), cfg); err != nil {
			t.Fatal(err)
		}
		if _, err := BindConsumer(ctx, js, scope, "unsafe_consumer"); !errors.Is(err, backbone.ErrInvalid) {
			t.Fatal("unsafe ACK policy accepted", err)
		}
	})
	t.Run("quarantine_failure_leaves_unacknowledged", func(t *testing.T) {
		if _, err := js.Publish(ctx, backbone.Prefix(scope)+".feedback", []byte(`{"event_id":"poison"}`)); err != nil {
			t.Fatal(err)
		}
		msg := next()
		if err := Process(ctx, msg, unavailableQuarantine{}); !errors.Is(err, backbone.ErrFull) {
			t.Fatal(err)
		}
		info, err := consumer.Info(ctx)
		if err != nil || info.NumAckPending != 1 {
			t.Fatal("failed quarantine ACKed", err)
		}
		if err = msg.Nak(); err != nil {
			t.Fatal(err)
		}
		consume()
	})
}

type unavailableInbox struct{}

func (unavailableInbox) Accept(context.Context, string, []byte) error { return backbone.ErrUnavailable }
func (unavailableInbox) Quarantine(context.Context, string, []byte, string) error {
	return backbone.ErrUnavailable
}

type unavailableQuarantine struct{}

func (unavailableQuarantine) Accept(context.Context, string, []byte) error {
	return backbone.ErrInvalid
}
func (unavailableQuarantine) Quarantine(context.Context, string, []byte, string) error {
	return backbone.ErrFull
}
