package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func checkComparisonBrowser(t *testing.T, ctx context.Context, dir, results, marker, traceUI string) {
	t.Helper()
	report := exec.CommandContext(ctx, "sh", "-eu", "-c", quickStart(t, marker))
	report.Dir = dir
	report.Env = append(os.Environ(), "XP_OFFLINE_TRACE_UI_URL=", "TRACE_UI_URL="+traceUI)
	if output, err := report.CombinedOutput(); err != nil {
		t.Fatalf("comparison view quick start failed: %s (%v)", output, err)
	}
	command := exec.CommandContext(ctx, "node", "comparison_browser.mjs", os.Getenv("XP_OFFLINE_BROWSER"), filepath.Join(dir, results), traceUI)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("comparison browser failed: %s (%v)", output, err)
	}
}

// Serve the exported spans using the Jaeger deep-link route.
func comparisonTraceBackend(t *testing.T, spans tracetest.SpanStubs) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jaeger/trace/{trace}", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Referer() != "" {
			t.Error("trace navigation sent authorization or a referrer to the backend")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for _, span := range spans {
			traceID, spanID := span.SpanContext.TraceID().String(), span.SpanContext.SpanID().String()
			if traceID != r.PathValue("trace") || spanID != r.URL.Query().Get("uiFind") {
				continue
			}
			var executionID string
			for _, attr := range span.Attributes {
				if attr.Key == "thinkpixelar.execution.id" {
					executionID = attr.Value.AsString()
				}
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"name": span.Name, "trace_id": traceID, "span_id": spanID, "execution_id": executionID,
			})
			return
		}
		http.NotFound(w, r)
	})
	backend := httptest.NewServer(mux)
	t.Cleanup(backend.Close)
	return backend.URL + "/jaeger"
}
