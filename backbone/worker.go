package backbone

import (
	"context"
	"math/rand/v2"
	"time"
)

// RunPublisher retries indefinitely without evicting evidence. OnError receives
// only a sanitized operational error, never payloads, subjects or credentials.
func RunPublisher(ctx context.Context, s *Store, p Publisher, onError func(error)) error {
	backoff := 250 * time.Millisecond
	for {
		err := s.Flush(ctx, p, 100)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		delay := 250 * time.Millisecond
		if err != nil {
			if onError != nil {
				onError(ErrUnavailable)
			}
			delay = backoff/2 + time.Duration(rand.Int64N(int64(backoff/2)+1))
			backoff = min(backoff*2, 30*time.Second)
		} else {
			backoff = 250 * time.Millisecond
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Inbox implementations must commit evidence and deduplication atomically.
// No external side effect may occur outside that transaction before returning nil.
type Inbox interface {
	Accept(context.Context, string, []byte) error
	Quarantine(context.Context, string, []byte, string) error
}
