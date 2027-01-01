package shadow

import (
	"bytes"
	"context"
	"io"
	"net/http"

	cp "thinkpixelxp/controlplane"
)

type servingOwner struct {
	url, token string
}

const protectedTurnMediaType = "application/vnd.thinkpixel.xp.protected-turn.v1+json"

// Forward only the normal serving request. The owner performs assignment and
// every gate check, and holds the runtime and operator credentials.
func (owner servingOwner) forward(ctx context.Context, client *http.Client, w http.ResponseWriter, raw []byte) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, owner.url, bytes.NewReader(raw))
	if err != nil {
		http.Error(w, "protected serving owner unavailable", http.StatusServiceUnavailable)
		return
	}
	req.Header.Set("Authorization", "Bearer "+owner.token)
	req.Header.Set("Content-Type", protectedTurnMediaType)
	res, err := client.Do(req)
	if err != nil {
		http.Error(w, "protected serving owner unavailable", http.StatusServiceUnavailable)
		return
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxWireBytes+1))
	executionID := res.Header.Get("X-XP-Execution-ID")
	if err != nil || len(body) > maxWireBytes || res.StatusCode == http.StatusOK &&
		(!cp.ValidID(executionID) || !jsonContent(res.Header)) {
		http.Error(w, "protected serving owner unavailable", http.StatusServiceUnavailable)
		return
	}
	if cp.ValidID(executionID) {
		w.Header().Set("X-XP-Execution-ID", executionID)
	}
	switch res.StatusCode {
	case http.StatusOK:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	case http.StatusBadGateway:
		http.Error(w, "control turn unavailable", http.StatusBadGateway)
	default:
		http.Error(w, "assigned variant unavailable", http.StatusServiceUnavailable)
	}
}
