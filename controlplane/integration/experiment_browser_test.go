package integration

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestExperimentOverviewQuickStart(t *testing.T) {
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
	guide, err := os.ReadFile(filepath.Join(root, "docs/experiments.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, found := strings.Cut(string(guide), "## Quick start")
	_, block, fenced := strings.Cut(section, "```sh\n")
	script, _, closed := strings.Cut(block, "```")
	if !found || !fenced || !closed {
		t.Fatal("quick start shell block missing")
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
	cmd := exec.CommandContext(ctx, "bash", "-s", "--", filepath.Join(root, "controlplane/integration/experiment_browser.mjs"), browser)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "XP_DATABASE_URL="+db, "XP_LISTEN="+address)
	cmd.Stdin = bytes.NewBufferString("trap 'exit 143' TERM\n" + script + `
if ! node "$1" "$2" "$dir" "$origin" "$api"; then
  cat "$dir/control.log" >&2
  exit 1
fi
`)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(fmt.Errorf("browser quick start: %w\n%s", err, out))
	}
	t.Log(string(out))
}
