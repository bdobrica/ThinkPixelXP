// Package artifacts adapts object storage to the existing scoped artifact port.
package artifacts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"

	cp "thinkpixelxp/controlplane"
	store "thinkpixelxp/objectstore"
	"thinkpixelxp/objectstore/s3"
	xp "thinkpixelxp/sdk/go/assignment"
)

// Resolver must only receive independently authorized scopes (as supplied by the
// control handler or the scope-bound ledger). Locators are deliberately ignored.
type Resolver struct{ Client *s3.Client }

func (r Resolver) Open(ctx context.Context, scope xp.Scope, ref xp.ArtifactReference) (io.ReadCloser, error) {
	if r.Client == nil {
		return nil, store.ErrStorage
	}
	s, err := r.Client.ForScope(scope)
	if err != nil {
		return nil, cp.ErrArtifact
	}
	b, err := s.GetObject(ctx, store.Key{Family: "artifacts", Digest: ref.Digest})
	if errors.Is(err, store.ErrNotFound) {
		return nil, fs.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func FromEnvironment() (cp.ArtifactResolver, error) {
	switch os.Getenv("XP_ARTIFACT_BACKEND") {
	case "", "directory":
		root := os.Getenv("XP_ARTIFACT_ROOT")
		if root == "" {
			return nil, store.ErrInvalid
		}
		return cp.DirectoryArtifacts{Root: root}, nil
	case "s3":
		client, err := s3.FromEnvironment()
		if err != nil {
			return nil, err
		}
		return Resolver{Client: client}, nil
	default:
		return nil, store.ErrInvalid
	}
}
