package integration

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Serve the already exported spans at the trace UI link shape. Each lookup
// must select an actual span from the disposable fallback run.
func browserTraceURL(t *testing.T, traces *traceBackend) string {
	t.Helper()
	if os.Getenv("XP_SHADOW_BROWSER") == "" {
		return ""
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		traceID, ok := strings.CutPrefix(r.URL.Path, "/jaeger/trace/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "" || r.Referer() != "" {
			t.Error("trace navigation sent comparison authentication or referrer to the backend")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		traces.mu.Lock()
		defer traces.mu.Unlock()
		for _, span := range traces.spans {
			if hex.EncodeToString(span.TraceId) == traceID && hex.EncodeToString(span.SpanId) == r.URL.Query().Get("uiFind") {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				fmt.Fprintf(w, "%s\nexecution.id=%s\nexecution.purpose=%s\n", span.Name,
					spanAttribute(span, "execution.id"), spanAttribute(span, "execution.purpose"))
				return
			}
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(backend.Close)
	return backend.URL + "/jaeger"
}

func checkBrowserComparison(t *testing.T, root, dir, url, inspectToken string) {
	t.Helper()
	browser := os.Getenv("XP_SHADOW_BROWSER")
	if browser == "" {
		t.Skip("set XP_SHADOW_BROWSER to a Chromium executable to run the browser quick start")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join(root, "shadow/integration/comparison_browser.mjs"),
		browser, dir, url, inspectToken)
	cmd.WaitDelay = 2 * time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser quick start: %v\n%s", err, out)
	}
}
