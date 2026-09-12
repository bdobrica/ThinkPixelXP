package telemetry

import (
	"context"
	"net"
	"net/url"
	"os"
	"testing"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// The script starts a disposable Collector with detailed output for synthetic
// fixtures only. The development stack never enables payload/attribute logging.
func TestCollectorOTLP(t *testing.T) {
	endpoint := os.Getenv("XP_TEST_OTEL_URL")
	if endpoint == "" {
		t.Skip("run make verify-otel for a real Collector")
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		t.Fatal("test requires a literal loopback endpoint")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(endpoint), otlptracehttp.WithProxy(nil))
	if err != nil {
		t.Fatal(err)
	}
	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter))
	defer provider.Shutdown(context.Background())
	parent, c := testContext(t)
	parent, err = WithContext(parent, c)
	if err != nil {
		t.Fatal(err)
	}
	spanctx, span := provider.Tracer("thinkpixelxp.telemetry/1.0.0").Start(parent, "xp-collector-synthetic")
	Annotate(spanctx)
	if Correlation(spanctx) == nil {
		t.Fatal("missing trace correlation")
	}
	span.End()
	if err = provider.ForceFlush(ctx); err != nil {
		t.Fatal(err)
	}
}
