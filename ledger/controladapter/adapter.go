// Package controladapter resolves XP-owned definitions through the control service
// port and runtime-owned workflow documents through an explicit scoped file adapter.
package controladapter

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

type Service interface {
	Get(context.Context, xp.Scope, cp.Kind, string, int64) ([]byte, error)
	Snapshot(context.Context, xp.Scope, string) ([]byte, error)
}
type Workflows interface {
	Get(context.Context, xp.Scope, string) ([]byte, error)
}
type Registry struct {
	Service   Service
	Workflows Workflows
}

func (r Registry) Get(ctx context.Context, scope xp.Scope, kind, id string, version int64) ([]byte, error) {
	if !cp.ValidScope(scope) || !cp.ValidID(id) {
		return nil, ledger.ErrReference
	}
	if kind == "workflows" {
		if r.Workflows == nil {
			return nil, ledger.ErrMissing
		}
		return r.Workflows.Get(ctx, scope, id)
	}
	if r.Service == nil {
		return nil, ledger.ErrMissing
	}
	var b []byte
	var err error
	if kind == "snapshots" {
		b, err = r.Service.Snapshot(ctx, scope, id)
	} else {
		switch cp.Kind(kind) {
		case cp.Iterations, cp.Pipelines, cp.Metrics, cp.Evaluators:
		default:
			return nil, ledger.ErrReference
		}
		b, err = r.Service.Get(ctx, scope, cp.Kind(kind), id, version)
	}
	if errors.Is(err, cp.ErrNotFound) {
		return nil, ledger.ErrMissing
	}
	if err != nil {
		return nil, ledger.ErrStorage
	}
	return b, nil
}

type ArtifactReader struct{ Resolver cp.ArtifactResolver }

func (a ArtifactReader) Read(ctx context.Context, scope xp.Scope, ref xp.ArtifactReference) ([]byte, error) {
	if a.Resolver == nil {
		return nil, ledger.ErrMissing
	}
	f, err := a.Resolver.Open(ctx, scope, ref)
	if err != nil {
		if errors.Is(err, cp.ErrArtifact) || errors.Is(err, os.ErrNotExist) {
			return nil, ledger.ErrMissing
		}
		return nil, ledger.ErrStorage
	}
	b, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return nil, ledger.ErrStorage
	}
	if len(b) > 1<<20 {
		return nil, ledger.ErrReference
	}
	return b, nil
}

// WorkflowFiles reads already-authorized runtime wire records, never another
// component's database. Root and its hierarchy must be operator-owned.
type WorkflowFiles struct{ Root string }

func (w WorkflowFiles) Get(ctx context.Context, scope xp.Scope, id string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if w.Root == "" {
		return nil, ledger.ErrMissing
	}
	if !cp.ValidScope(scope) || !cp.ValidID(id) {
		return nil, ledger.ErrReference
	}
	h := func(s string) string { return hex.EncodeToString([]byte(s)) }
	root, err := os.OpenRoot(w.Root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ledger.ErrMissing
		}
		return nil, ledger.ErrStorage
	}
	defer root.Close()
	f, err := root.Open(filepath.Join(h(scope.OrganizationID), h(scope.ProjectID), h(scope.EnvironmentID), h(id)+".json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ledger.ErrMissing
		}
		return nil, ledger.ErrStorage
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return nil, ledger.ErrStorage
	}
	if len(b) > 1<<20 {
		return nil, ledger.ErrReference
	}
	return b, nil
}
