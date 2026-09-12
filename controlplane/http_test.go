package controlplane

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"testing"
	xp "thinkpixelxp/sdk/go/assignment"
)

func TestAuthorizationPrecedesService(t *testing.T) {
	scope := xp.Scope{OrganizationID: "org", ProjectID: "project", EnvironmentID: "env"}
	var random [32]byte
	_, _ = rand.Read(random[:])
	token := hex.EncodeToString(random[:])
	h := Handler{Auth: Tokens{sha256.Sum256([]byte(token)): {ActorID: "reader", Scope: scope, Write: false}}}
	for _, tc := range []struct {
		method, path, auth string
		status             int
	}{{"GET", "/v1/organizations/org/projects/project/environments/env/snapshot", "", 401}, {"PUT", "/v1/organizations/org/projects/project/environments/env", "Bearer " + token, 403}, {"GET", "/v1/organizations/org/projects/other/environments/env/snapshot", "Bearer " + token, 403}} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Header.Set("Authorization", tc.auth)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatal(w.Code, tc.status)
		}
	}
}
