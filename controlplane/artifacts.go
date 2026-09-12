package controlplane

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	xp "thinkpixelxp/sdk/go/assignment"
)

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

func ValidID(id string) bool { return identifier.MatchString(id) }
func ValidScope(s xp.Scope) bool {
	return ValidID(s.OrganizationID) && ValidID(s.ProjectID) && ValidID(s.EnvironmentID)
}

// DirectoryArtifacts resolves digest-named files beneath a trusted scoped directory.
// Locators are deliberately ignored; no arbitrary path or URL is opened.
type DirectoryArtifacts struct{ Root string }

func (d DirectoryArtifacts) Open(ctx context.Context, s xp.Scope, ref xp.ArtifactReference) (io.ReadCloser, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !ValidScope(s) || !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(ref.Digest) {
		return nil, ErrArtifact
	}
	root, err := os.OpenRoot(filepath.Join(d.Root, s.OrganizationID, s.ProjectID, s.EnvironmentID))
	if err != nil {
		return nil, ErrArtifact
	}
	defer root.Close()
	f, err := root.Open(strings.TrimPrefix(ref.Digest, "sha256:"))
	if err != nil {
		return nil, ErrArtifact
	}
	return f, nil
}
