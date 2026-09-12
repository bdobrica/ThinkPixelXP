package analytics

import (
	"context"
	"errors"
	"testing"
	"time"

	"thinkpixelxp/ledger"
)

type sourceFunc func() (ledger.Projection, error)

func (f sourceFunc) Load() (ledger.Projection, error) { return f() }

type sinkFunc func(context.Context, ledger.Projection) error

func (f sinkFunc) Publish(ctx context.Context, p ledger.Projection) error { return f(ctx, p) }

func TestWorkerRetriesWithoutNewEvidence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	calls, loads, reports := 0, 0, 0
	source := sourceFunc(func() (ledger.Projection, error) {
		loads++
		if loads == 1 {
			return ledger.Projection{}, nil
		}
		return ledger.Projection{SchemaVersion: "1.0.0", Revision: 7}, nil
	})
	sink := sinkFunc(func(_ context.Context, p ledger.Projection) error {
		calls++
		if p.Revision != 7 {
			t.Fatal("changed revision")
		}
		if calls == 1 {
			return errors.New("sink unavailable")
		}
		cancel()
		return nil
	})
	err := Run(ctx, source, sink, time.Millisecond, func(error) { reports++ })
	if !errors.Is(err, context.Canceled) || calls != 2 || reports != 1 || loads != 3 {
		t.Fatal(err, calls, reports, loads)
	}
	if err := Run(context.Background(), nil, sink, time.Second, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
