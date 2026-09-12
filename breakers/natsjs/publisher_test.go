package natsjs

import (
	"context"
	"github.com/nats-io/nats.go/jetstream"
	"os"
	"testing"
	connection "thinkpixelxp/backbone/natsjs"
	"thinkpixelxp/breakers"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

func TestOperationalStream(t *testing.T) {
	url := os.Getenv("XP_TEST_NATS_URL")
	if url == "" {
		t.Skip("make verify-nats supplies a disposable broker")
	}
	nc, err := connection.Connect(connection.ConnectionOptions{URL: url, AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	scope := xp.Scope{OrganizationID: "breaker-test", ProjectID: "synthetic", EnvironmentID: "test"}
	config := connection.StreamConfig(scope, 1, 1<<20)
	config.Name = Stream(scope)
	config.Subjects = []string{Subject(scope)}
	s, err := js.CreateStream(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	p := Publisher{JS: js, Scope: scope}
	e := breakers.Event{SchemaVersion: "1.0.0", Scope: scope, EventID: "trip-1", PolicyID: "limits", ExperimentID: "exp", ExperimentVersion: 1, VariantID: "A", Action: "trip", Reason: "max_tool_calls", ActorID: "runtime", ExecutionID: "run", AssignmentID: "assigned", OccurredAt: "2026-09-12T00:00:00Z"}
	if err = p.Publish(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err = p.Publish(ctx, e); err != nil {
		t.Fatal(err)
	}
	info, err := s.Info(ctx)
	if err != nil || info.State.Msgs != 1 {
		t.Fatal(info, err)
	}
	e.Scope.ProjectID = "foreign"
	if p.Publish(ctx, e) == nil {
		t.Fatal("cross-scope publication")
	}
}
