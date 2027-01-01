package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	"thinkpixelxp/breakers"
)

func checkBrowserBreakerStatus(t *testing.T, url, inspectFile, state string, trip breakers.Event) {
	t.Helper()
	browser := os.Getenv("XP_SHADOW_BROWSER")
	if browser == "" {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	expected, err := json.Marshal(trip)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "node", "breaker_status_browser.mjs", browser, t.TempDir(), url, inspectFile, state, string(expected))
	cmd.WaitDelay = 2 * time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser status %s: %v\n%s", state, err, out)
	}
}
