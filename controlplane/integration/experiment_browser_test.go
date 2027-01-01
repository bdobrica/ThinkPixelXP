package integration

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestExperimentHistoryQuickStart(t *testing.T) {
	traceUI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		traceID, ok := strings.CutPrefix(r.URL.Path, "/trace/")
		if !ok || len(traceID) != 32 || r.URL.Query().Get("uiFind") != traceID[16:] || r.Header.Get("Authorization") != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "%s/%s", traceID, r.URL.Query().Get("uiFind"))
	}))
	defer traceUI.Close()
	t.Setenv("XP_SERVING_TRACE_UI_URL", traceUI.URL)
	runExperimentBrowser(t, "experiments.md", "experiment_browser.mjs", func(guide string) string {
		setup := commandBlock(t, guide, "## Quick start")
		refresh := commandBlock(t, guide, "### Refresh the preview")
		return setup + `
if ! node "$1" "$2" "$dir" "$origin" "$api" initial; then
  cat "$dir/control.log" >&2
  exit 1
fi
` + refresh + `
if ! node "$1" "$2" "$dir" "$origin" "$api" refreshed; then
  cat "$dir/control-next.log" >&2
  exit 1
fi
`
	})
}

func TestServingLatencyQuickStart(t *testing.T) {
	runExperimentBrowser(t, "serving-latency.md", "serving_latency_browser.mjs", func(guide string) string {
		return commandBlock(t, guide, "## Quick start") + `
node "$1" "$2" "$dir" "$origin" "$api"
`
	})
}

func runExperimentBrowser(t *testing.T, guideFile, browserFile string, commands func(string) string) {
	t.Helper()
	browser := os.Getenv("XP_EXPERIMENT_BROWSER")
	if browser == "" {
		t.Skip("run make verify-experiment-browser to provision PostgreSQL and Chromium")
	}
	db := os.Getenv("XP_TEST_DATABASE_URL")
	if db == "" {
		t.Fatal("XP_TEST_DATABASE_URL must identify a disposable PostgreSQL database")
	}
	_, source, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	guide, err := os.ReadFile(filepath.Join(root, "docs", guideFile))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	// Keep the quick-start shell and its EXIT cleanup alive while the browser
	// uses the exact server and fixture that the operator commands created.
	cmd := exec.CommandContext(ctx, "bash", "-s", "--", filepath.Join(root, "controlplane/integration", browserFile), browser)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "XP_DATABASE_URL="+db, "XP_LISTEN="+address, "PYTHONDONTWRITEBYTECODE=1")
	cmd.Stdin = bytes.NewBufferString("trap 'exit 143' TERM\n" + commands(string(guide)))
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(fmt.Errorf("browser quick start: %w\n%s", err, out))
	}
	t.Log(string(out))
}

func commandBlock(t *testing.T, guide, heading string) string {
	t.Helper()
	_, section, found := strings.Cut(guide, heading+"\n")
	_, block, fenced := strings.Cut(section, "```sh\n")
	script, _, closed := strings.Cut(block, "```")
	if !found || !fenced || !closed {
		t.Fatalf("shell block missing under %s", heading)
	}
	return script
}
