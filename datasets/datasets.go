// Package datasets creates bounded, self-contained offline scenario snapshots.
// It does not execute scenarios, authorize Runs or implement statistical sampling.
package datasets

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sort"
	"thinkpixelxp/contracts"
	store "thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
)

const Schema = "urn:thinkpixel:xp:datasets:1.0.0#/$defs/"
const MediaType = "application/vnd.thinkpixel.xp.dataset+json;version=1.0.0"

// MaxBytes also fits the existing ledger reference-retention limit.
const MaxBytes = 1 << 20

var ErrInvalid = errors.New("invalid dataset or scenario")
var ErrStorage = errors.New("dataset artifact storage unavailable")

// Blobs must be bound to the Service's independently authorized scope. No delete
// port is exposed: snapshots and their embedded fixtures are retained together.
type Blobs interface {
	PutObject(context.Context, store.Key, []byte) error
	GetObject(context.Context, store.Key) ([]byte, error)
}
type Service struct {
	Scope xp.Scope
	Blobs Blobs
}

func parse(kind string, b []byte) (map[string]any, error) {
	if len(b) > MaxBytes {
		return nil, ErrInvalid
	}
	m, err := contracts.Validate(Schema+kind, b)
	if err != nil {
		return nil, ErrInvalid
	}
	return m, nil
}
func scopeOf(v any) xp.Scope {
	b, _ := json.Marshal(v)
	var s xp.Scope
	_ = json.Unmarshal(b, &s)
	return s
}
func scenarios(m map[string]any, scope xp.Scope, stripLocators bool) (map[string]bool, error) {
	if !store.ValidScope(scope) || scopeOf(m["scope"]) != scope {
		return nil, ErrInvalid
	}
	refs := map[string]bool{}
	ids := map[string]bool{}
	for _, value := range m["scenarios"].([]any) {
		scenario := value.(map[string]any)
		id := scenario["scenario_id"].(string)
		if scopeOf(scenario["scope"]) != scope || ids[id] {
			return nil, ErrInvalid
		}
		ids[id] = true
		ref := scenario["initial_state"].(map[string]any)
		// Locators are neither retained capabilities nor fetch destinations.
		if _, ok := ref["locator"]; ok && !stripLocators {
			return nil, ErrInvalid
		}
		delete(ref, "locator")
		refs[ref["digest"].(string)] = true
	}
	return refs, nil
}

// Create verifies every fixture, embeds its exact bytes, uploads one immutable
// snapshot, verifies its readback, then returns existing v1 DatasetMetadata bytes
// ready for explicit control-plane publication. Partial failures never publish.
func (s Service) Create(ctx context.Context, draft []byte) ([]byte, error) {
	m, err := parse("Draft", draft)
	if err != nil {
		return nil, err
	}
	refs, err := scenarios(m, s.Scope, true)
	if err != nil {
		return nil, err
	}
	if s.Blobs == nil {
		return nil, ErrStorage
	}
	digests := make([]string, 0, len(refs))
	for d := range refs {
		digests = append(digests, d)
	}
	sort.Strings(digests)
	fixtures := make([]any, 0, len(digests))
	size := len(draft)
	for _, d := range digests {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		b, e := s.Blobs.GetObject(ctx, store.Key{Family: "artifacts", Digest: d})
		if e != nil {
			return nil, ErrStorage
		}
		if len(b) > MaxBytes || store.Digest(b) != d {
			return nil, ErrInvalid
		}
		size += base64.StdEncoding.EncodedLen(len(b))
		if size > MaxBytes {
			return nil, ErrInvalid
		}
		fixtures = append(fixtures, map[string]any{"digest": d, "bytes_base64": base64.StdEncoding.EncodeToString(b)})
	}
	list := m["scenarios"].([]any)
	sort.Slice(list, func(i, j int) bool {
		return list[i].(map[string]any)["scenario_id"].(string) < list[j].(map[string]any)["scenario_id"].(string)
	})
	m["fixtures"] = fixtures
	b, err := json.Marshal(m)
	if err != nil {
		return nil, ErrInvalid
	}
	ref := xp.ArtifactReference{Digest: store.Digest(b), MediaType: MediaType}
	if _, err := Decode(s.Scope, ref, b); err != nil {
		return nil, err
	}
	key := store.Key{Family: "artifacts", Digest: ref.Digest}
	if s.Blobs.PutObject(ctx, key, b) != nil {
		return nil, ErrStorage
	}
	retained, err := s.Blobs.GetObject(ctx, key)
	if err != nil {
		return nil, ErrStorage
	}
	if _, err := Decode(s.Scope, ref, retained); err != nil {
		return nil, err
	}
	metadata := map[string]any{"schema_version": "1.0.0", "scope": m["scope"], "dataset_id": m["dataset_id"], "dataset_version": m["dataset_version"], "name": m["name"], "snapshot": ref, "published_at": m["created_at"]}
	result, _ := json.Marshal(metadata)
	if _, err := contracts.Validate(contracts.Control+"DatasetMetadata", result); err != nil {
		return nil, ErrInvalid
	}
	return result, nil
}

// Decode validates exact snapshot identity, scope, scenario uniqueness and the
// complete fixture closure without consulting any network or external locator.
// Returned maps/bytes are fresh per call; changing them does not change identity.
func Decode(scope xp.Scope, ref xp.ArtifactReference, b []byte) (map[string]any, error) {
	if ref.MediaType != MediaType || len(b) > MaxBytes || store.Digest(b) != ref.Digest {
		return nil, ErrInvalid
	}
	m, err := parse("Snapshot", b)
	if err != nil {
		return nil, err
	}
	refs, err := scenarios(m, scope, false)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, v := range m["fixtures"].([]any) {
		f := v.(map[string]any)
		d := f["digest"].(string)
		encoded := f["bytes_base64"].(string)
		raw, e := base64.StdEncoding.Strict().DecodeString(encoded)
		if e != nil || base64.StdEncoding.EncodeToString(raw) != encoded || store.Digest(raw) != d || !refs[d] || seen[d] {
			return nil, ErrInvalid
		}
		seen[d] = true
	}
	if len(seen) != len(refs) {
		return nil, ErrInvalid
	}
	return m, nil
}

// Load requires trusted published metadata, not a manifest self-asserting that it
// was published. Registry authentication/version immutability remains external.
func (s Service) Load(ctx context.Context, metadata []byte) (map[string]any, error) {
	if s.Blobs == nil {
		return nil, ErrInvalid
	}
	return Load(ctx, s.Scope, metadata, func(ctx context.Context, ref xp.ArtifactReference) ([]byte, error) {
		return s.Blobs.GetObject(ctx, store.Key{Family: "artifacts", Digest: ref.Digest})
	})
}

// Load reads a published snapshot using only scoped artifact read access.
func Load(ctx context.Context, scope xp.Scope, metadata []byte, read func(context.Context, xp.ArtifactReference) ([]byte, error)) (map[string]any, error) {
	if len(metadata) > MaxBytes || read == nil {
		return nil, ErrInvalid
	}
	m, err := contracts.Validate(contracts.Control+"DatasetMetadata", metadata)
	if err != nil || scopeOf(m["scope"]) != scope {
		return nil, ErrInvalid
	}
	raw, _ := json.Marshal(m["snapshot"])
	var ref xp.ArtifactReference
	_ = json.Unmarshal(raw, &ref)
	b, err := read(ctx, ref)
	if err != nil {
		return nil, ErrStorage
	}
	snapshot, err := Decode(scope, ref, b)
	if err != nil {
		return nil, err
	}
	for _, key := range []string{"dataset_id", "dataset_version", "name"} {
		if snapshot[key] != m[key] {
			return nil, ErrInvalid
		}
	}
	return snapshot, nil
}
