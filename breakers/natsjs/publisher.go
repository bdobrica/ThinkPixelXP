// Package natsjs publishes operational breaker events on a separate, scoped
// stream. They must never be injected into the semantic v1 evidence consumer.
package natsjs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/nats-io/nats.go/jetstream"
	"thinkpixelxp/backbone"
	"thinkpixelxp/breakers"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

func Subject(scope xp.Scope) string {
	return fmt.Sprintf("xp.breakers.v1.%x.%x.%x", scope.OrganizationID, scope.ProjectID, scope.EnvironmentID)
}
func Stream(scope xp.Scope) string {
	return fmt.Sprintf("XP_BREAKERS_%x", sha256.Sum256([]byte(Subject(scope))))
}

type Publisher struct {
	JS      jetstream.JetStream
	Scope   xp.Scope
	Timeout time.Duration
}

func (p Publisher) Publish(ctx context.Context, e breakers.Event) error {
	if p.JS == nil || !backbone.ValidScope(p.Scope) || e.Scope != p.Scope {
		return breakers.ErrInvalid
	}
	b, err := json.Marshal(e)
	if err != nil {
		return breakers.ErrInvalid
	}
	if _, err = contracts.Validate(breakers.Schema+"Event", b); err != nil {
		return breakers.ErrInvalid
	}
	timeout := p.Timeout
	if timeout == 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ack, err := p.JS.Publish(ctx, Subject(p.Scope), b, jetstream.WithMsgID(fmt.Sprintf("%s:%s:%x", Stream(p.Scope), e.EventID, sha256.Sum256(b))), jetstream.WithExpectStream(Stream(p.Scope)), jetstream.WithRetryAttempts(0))
	if err != nil || ack == nil || ack.Stream != Stream(p.Scope) {
		return breakers.ErrUnavailable
	}
	return nil
}
