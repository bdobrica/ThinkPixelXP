package telemetry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
)

const Header = "X-ThinkPixel-XP-Context"
const MaxHeaderBytes = 4096

// InjectInternal is explicit opt-in for an independently authorized internal
// destination. Do not use it on general-purpose or third-party HTTP clients.
func InjectInternal(ctx context.Context, h http.Header, authorizedScope xp.Scope) error {
	clearHeader(h, Header)
	c, ok := FromContext(ctx)
	if !ok || c.Scope != authorizedScope || validate(c) != nil || h == nil {
		return ErrContext
	}
	b, _ := json.Marshal(c)
	value := base64.RawURLEncoding.EncodeToString(b)
	if len(value) > MaxHeaderBytes {
		return ErrContext
	}
	h.Set(Header, value)
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(h))
	return nil
}

// ExtractInternal requires a scope established by authentication outside headers.
// A missing, duplicate, invalid or mismatched XP header clears inherited XP data.
// It does not validate the claimed assignment against the ledger/runtime.
func ExtractInternal(ctx context.Context, h http.Header, authorizedScope xp.Scope) (context.Context, error) {
	ctx = context.WithValue(ctx, contextKey{}, ExperimentContext{})
	var values []string
	for k, v := range h {
		if strings.EqualFold(k, Header) {
			values = append(values, v...)
		}
	}
	if len(values) == 0 {
		return ctx, nil
	}
	if len(values) != 1 || len(values[0]) > MaxHeaderBytes {
		return ctx, ErrContext
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(values[0])
	if err != nil || base64.RawURLEncoding.EncodeToString(b) != values[0] {
		return ctx, ErrContext
	}
	doc, err := contracts.Validate(Schema, b)
	if err != nil {
		return ctx, ErrContext
	}
	// Normalize valid JSON integer representations before decoding Go integers.
	b, _ = json.Marshal(doc)
	var c ExperimentContext
	if json.Unmarshal(b, &c) != nil || c.Scope != authorizedScope {
		return ctx, ErrContext
	}
	ctx = propagation.TraceContext{}.Extract(ctx, propagation.HeaderCarrier(h))
	return WithContext(ctx, c)
}

func clearHeader(h http.Header, name string) {
	for k := range h {
		if strings.EqualFold(k, name) {
			delete(h, k)
		}
	}
}

// ExternalTransport is a safe-by-default HTTP boundary, including redirect hops.
// Wrap the application's trusted instrumentation transport with this adapter.
// It strips XP headers, all baggage and tracestate (which may hide internal data),
// while retaining traceparent. It never modifies the caller's request or context.
// Base must not independently manufacture internal metadata from another source.
type ExternalTransport struct{ Base http.RoundTripper }

func (t ExternalTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	ctx := context.WithValue(r.Context(), contextKey{}, ExperimentContext{})
	ctx = baggage.ContextWithoutBaggage(ctx)
	sc := trace.SpanContextFromContext(ctx).WithTraceState(trace.TraceState{})
	ctx = trace.ContextWithSpanContext(ctx, sc)
	clone := r.Clone(ctx)
	clearHeader(clone.Header, Header)
	clearHeader(clone.Header, "Baggage")
	clearHeader(clone.Header, "Tracestate")
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}
