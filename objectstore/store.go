// Package objectstore defines XP's tenant-scoped, content-addressed blob port.
// Scope is routing information; callers must authorize it before constructing a store.
package objectstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

var (
	ErrInvalid   = errors.New("invalid object storage request")
	ErrNotFound  = errors.New("object not found")
	ErrStorage   = errors.New("object storage unavailable")
	ErrIntegrity = errors.New("object digest or size mismatch")
	ErrRetention = errors.New("object deletion not authorized by retention policy")
)

const DefaultMaxBytes int64 = 64 << 20

// Key families are independent namespaces, not content types or authorization grants.
// Published ArtifactReferences always resolve in the artifacts family.
type Key struct{ Family, Digest string }
type Info struct {
	Key  Key
	Size int64
}
type Page struct {
	Objects []Info
	Next    string
}

type Store interface {
	PutObject(context.Context, Key, []byte) error
	GetObject(context.Context, Key) ([]byte, error)
	HeadObject(context.Context, Key) (Info, error)
	DeleteObject(context.Context, Key) error
	ListObjects(context.Context, string, string, int, string) (Page, error)
}

// SignedReader is optional. URLs are short-lived bearer credentials, never artifacts.
// There is no signed PUT: uploads must pass digest validation and immutable creation.
type SignedReader interface {
	PresignGet(context.Context, Key, time.Duration) (string, error)
}

// Retention must check retention deadlines, legal holds and live references and
// exclude concurrent publication until release. No implementation is enabled by
// default. A hook that merely checks age does not satisfy this contract.
type Retention interface {
	AcquireDelete(context.Context, xp.Scope, Key) (release func(), err error)
}

var id = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var digest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var prefix = regexp.MustCompile(`^[0-9a-f]{0,64}$`)

func ValidScope(s xp.Scope) bool {
	return id.MatchString(s.OrganizationID) && id.MatchString(s.ProjectID) && id.MatchString(s.EnvironmentID)
}
func ValidFamily(f string) bool {
	switch f {
	case "artifacts", "datasets", "fixtures", "traces", "evaluations", "evidence":
		return true
	}
	return false
}
func ValidKey(k Key) bool    { return ValidFamily(k.Family) && digest.MatchString(k.Digest) }
func Digest(b []byte) string { sum := sha256.Sum256(b); return "sha256:" + hex.EncodeToString(sum[:]) }

// Prefix is a stable v1 physical layout. Hex encoding preserves case and excludes
// path separators; equal content in different tenants never shares a key.
func Prefix(s xp.Scope, family, digestPrefix string) (string, error) {
	if !ValidScope(s) || !ValidFamily(family) || !prefix.MatchString(digestPrefix) {
		return "", ErrInvalid
	}
	return "v1/org/" + hex.EncodeToString([]byte(s.OrganizationID)) + "/project/" + hex.EncodeToString([]byte(s.ProjectID)) + "/environment/" + hex.EncodeToString([]byte(s.EnvironmentID)) + "/" + family + "/" + digestPrefix, nil
}
func ObjectKey(s xp.Scope, k Key) (string, error) {
	if !ValidKey(k) {
		return "", ErrInvalid
	}
	return Prefix(s, k.Family, strings.TrimPrefix(k.Digest, "sha256:"))
}
