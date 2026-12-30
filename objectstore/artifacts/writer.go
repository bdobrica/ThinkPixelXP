package artifacts

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
)

// Put writes immutable bytes in the same scope and family used by the resolver.
func Put(ctx context.Context, resolver cp.ArtifactResolver, scope xp.Scope, ref xp.ArtifactReference, body []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !cp.ValidScope(scope) || objectstore.Digest(body) != ref.Digest {
		return objectstore.ErrIntegrity
	}
	switch r := resolver.(type) {
	case Resolver:
		store, err := r.Client.ForScope(scope)
		if err != nil {
			return err
		}
		return store.PutObject(ctx, objectstore.Key{Family: "artifacts", Digest: ref.Digest}, body)
	case cp.DirectoryArtifacts:
		root, err := os.OpenRoot(filepath.Join(r.Root, scope.OrganizationID, scope.ProjectID, scope.EnvironmentID))
		if err != nil {
			return err
		}
		defer root.Close()
		return putDirectory(root, strings.TrimPrefix(ref.Digest, "sha256:"), body)
	default:
		return objectstore.ErrInvalid
	}
}

func putDirectory(root *os.Root, name string, body []byte) error {
	tmp := ".artifact-" + rand.Text()
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0640)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, writeErr := file.Write(body)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := root.Link(tmp, name); errors.Is(err, fs.ErrExist) {
		existing, err := root.Open(name)
		if err != nil {
			return err
		}
		defer existing.Close()
		got, err := io.ReadAll(io.LimitReader(existing, int64(len(body))+1))
		if err != nil || !bytes.Equal(got, body) {
			return objectstore.ErrIntegrity
		}
	} else if err != nil {
		return err
	}
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
