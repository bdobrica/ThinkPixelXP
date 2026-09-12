package controladapter

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

func TestWorkflowFilesScopeAndPathBoundary(t *testing.T) {
	scope := xp.Scope{OrganizationID: "org.with.dots", ProjectID: "project", EnvironmentID: "test"}
	root := t.TempDir()
	h := func(s string) string { return hex.EncodeToString([]byte(s)) }
	dir := filepath.Join(root, h(scope.OrganizationID), h(scope.ProjectID), h(scope.EnvironmentID))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"synthetic":"runtime-owned"}`)
	if err := os.WriteFile(filepath.Join(dir, h("workflow")+".json"), body, 0600); err != nil {
		t.Fatal(err)
	}
	w := WorkflowFiles{Root: root}
	b, err := w.Get(context.Background(), scope, "workflow")
	if err != nil || string(b) != string(body) {
		t.Fatal(err)
	}
	foreign := scope
	foreign.EnvironmentID = "other"
	if _, err = w.Get(context.Background(), foreign, "workflow"); !errors.Is(err, ledger.ErrMissing) {
		t.Fatal("cross-scope lookup", err)
	}
	if _, err = w.Get(context.Background(), scope, "../workflow"); !errors.Is(err, ledger.ErrReference) {
		t.Fatal("unsafe ID", err)
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err = os.WriteFile(outside, body, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(dir, h("escape")+".json")); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Get(context.Background(), scope, "escape"); err == nil {
		t.Fatal("root-escaping symlink followed")
	}
}
