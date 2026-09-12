package breakers

import (
	"context"
	"sync"
	"thinkpixelxp/controlplane"
	xp "thinkpixelxp/sdk/go/assignment"
)

// Cancellations is a runtime-local Aborter. Hooks must propagate cancellation to
// provider/tool calls. It cannot undo side effects or kill an uncooperative process.
// Retain execution IDs for this adapter's lifetime; never register a second run
// under an old ID. Restart recovery and remote kill belong to runtime adapters.
type Cancellations struct {
	mu    sync.Mutex
	runs  map[string]context.CancelCauseFunc
	scope xp.Scope
}

func NewCancellations(scope xp.Scope) (*Cancellations, error) {
	if !controlplane.ValidScope(scope) {
		return nil, ErrInvalid
	}
	return &Cancellations{scope: scope}, nil
}

func (c *Cancellations) Register(parent context.Context, id string) (context.Context, error) {
	if !controlplane.ValidScope(c.scope) || !controlplane.ValidID(id) {
		return nil, ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.runs == nil {
		c.runs = map[string]context.CancelCauseFunc{}
	}
	if _, ok := c.runs[id]; ok {
		return nil, ErrConflict
	}
	if len(c.runs) >= 10000 {
		return nil, ErrFull
	}
	ctx, cancel := context.WithCancelCause(parent)
	c.runs[id] = cancel
	return ctx, nil
}
func (c *Cancellations) Abort(_ context.Context, e Event) error {
	if !controlplane.ValidScope(c.scope) || e.Scope != c.scope || e.Action != "trip" {
		return ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cancel := c.runs[e.ExecutionID]; cancel != nil {
		cancel(ErrDenied)
	}
	return nil
}
