// Package assignment implements the local xp-sha256-v1 decision contract.
package assignment

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"
)

type Scope struct {
	OrganizationID string `json:"organization_id"`
	ProjectID      string `json:"project_id"`
	EnvironmentID  string `json:"environment_id"`
}
type Subject struct {
	Unit      string `json:"unit"`
	SubjectID string `json:"subject_id"`
}
type ArtifactReference struct {
	Digest    string  `json:"digest"`
	MediaType string  `json:"media_type"`
	Locator   *string `json:"locator,omitempty"`
}
type PipelineReference struct {
	PipelineID      string `json:"pipeline_id"`
	PipelineVersion int64  `json:"pipeline_version"`
}
type Variant struct {
	VariantID        string            `json:"variant_id"`
	Name             string            `json:"name"`
	Pipeline         PipelineReference `json:"pipeline"`
	AllocationWeight int64             `json:"allocation_weight"`
}
type Experiment struct {
	ExperimentID       string            `json:"experiment_id"`
	ExperimentVersion  int64             `json:"experiment_version"`
	RandomizationUnit  string            `json:"randomization_unit"`
	Eligibility        ArtifactReference `json:"eligibility"`
	Variants           []Variant         `json:"variants"`
	State              string            `json:"state"`
	TrafficBasisPoints int64             `json:"traffic_basis_points"`
}
type Snapshot struct {
	SchemaVersion string       `json:"schema_version"`
	Algorithm     string       `json:"algorithm"`
	Scope         Scope        `json:"scope"`
	SnapshotID    string       `json:"snapshot_id"`
	Revision      int64        `json:"revision"`
	Experiments   []Experiment `json:"experiments"`
}
type Assignment struct {
	AssignmentID      string            `json:"assignment_id"`
	ExperimentID      string            `json:"experiment_id"`
	ExperimentVersion int64             `json:"experiment_version"`
	VariantID         string            `json:"variant_id"`
	Subject           Subject           `json:"subject"`
	Pipeline          PipelineReference `json:"pipeline"`
	ConfigSnapshotID  string            `json:"config_snapshot_id"`
	AssignedAt        string            `json:"assigned_at"`
}
type Result struct {
	Status     string      `json:"status"`
	Assignment *Assignment `json:"assignment,omitempty"`
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var timestampPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[Tt]\d{2}:\d{2}:\d{2}(?:\.\d+)?Z$`)

func validID(s string) bool     { return idPattern.MatchString(s) }
func validVersion(n int64) bool { return n >= 1 && n <= 2147483647 }
func validString(s string) bool { return len(s) > 0 && utf8.ValidString(s) }
func validUnit(s string) bool {
	return s == "request" || s == "user" || s == "session" || s == "workflow_instance"
}
func validPurpose(s string) bool {
	return s == "production" || s == "shadow" || s == "offline" || s == "evaluation" || s == "replay"
}
func (s Scope) valid() bool {
	return validID(s.OrganizationID) && validID(s.ProjectID) && validID(s.EnvironmentID)
}
func clone[T any](v T) T  { b, _ := json.Marshal(v); var out T; _ = json.Unmarshal(b, &out); return out }
func equal(a, b any) bool { x, _ := json.Marshal(a); y, _ := json.Marshal(b); return bytes.Equal(x, y) }

// ValidateSnapshot checks the projection's shape-independent invariants.
// Use ParseSnapshot or RefreshJSON at a JSON wire boundary to check required fields.
func ValidateSnapshot(s Snapshot) error {
	if s.SchemaVersion != "1.0.0" || s.Algorithm != "xp-sha256-v1" || !s.Scope.valid() || !validID(s.SnapshotID) || !validVersion(s.Revision) || s.Experiments == nil {
		return errors.New("invalid snapshot")
	}
	seen := map[string]bool{}
	for _, e := range s.Experiments {
		if !validID(e.ExperimentID) || !validVersion(e.ExperimentVersion) || seen[e.ExperimentID] || !validUnit(e.RandomizationUnit) || (e.State != "running" && e.State != "paused") || e.TrafficBasisPoints < 0 || e.TrafficBasisPoints > 10000 {
			return errors.New("invalid experiment")
		}
		seen[e.ExperimentID] = true
		if !digestPattern.MatchString(e.Eligibility.Digest) || !validString(e.Eligibility.MediaType) || (e.Eligibility.Locator != nil && !validString(*e.Eligibility.Locator)) {
			return errors.New("invalid artifact")
		}
		if len(e.Variants) != 2 {
			return errors.New("expected two variants")
		}
		var total int64
		for _, v := range e.Variants {
			if !validID(v.VariantID) || !validString(v.Name) || !validID(v.Pipeline.PipelineID) || !validVersion(v.Pipeline.PipelineVersion) || v.AllocationWeight < 1 || v.AllocationWeight > 10000 {
				return errors.New("invalid variant")
			}
			total += v.AllocationWeight
		}
		if total != 10000 || e.Variants[0].VariantID == e.Variants[1].VariantID {
			return errors.New("invalid allocation")
		}
	}
	return nil
}

// required rejects omitted/null fields before decoding into Go zero values.
func required(v any, fields ...string) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("invalid object")
	}
	for _, f := range fields {
		if m[f] == nil {
			return nil, errors.New("missing field")
		}
	}
	for _, v := range m {
		if v == nil {
			return nil, errors.New("null field")
		}
	}
	return m, nil
}
func snapshotShape(v any) error {
	s, err := required(v, "schema_version", "algorithm", "scope", "snapshot_id", "revision", "experiments")
	if err != nil {
		return err
	}
	if _, err = required(s["scope"], "organization_id", "project_id", "environment_id"); err != nil {
		return err
	}
	exps, ok := s["experiments"].([]any)
	if !ok {
		return errors.New("invalid experiments")
	}
	for _, raw := range exps {
		e, err := required(raw, "experiment_id", "experiment_version", "randomization_unit", "eligibility", "variants", "state", "traffic_basis_points")
		if err != nil {
			return err
		}
		if _, err = required(e["eligibility"], "digest", "media_type"); err != nil {
			return err
		}
		vs, ok := e["variants"].([]any)
		if !ok {
			return errors.New("invalid variants")
		}
		for _, raw := range vs {
			v, err := required(raw, "variant_id", "name", "pipeline", "allocation_weight")
			if err != nil {
				return err
			}
			if _, err = required(v["pipeline"], "pipeline_id", "pipeline_version"); err != nil {
				return err
			}
		}
	}
	return nil
}

// ParseSnapshot rejects unknown fields and accepts integer-valued JSON numbers.
func ParseSnapshot(data []byte) (Snapshot, error) {
	var s Snapshot
	var raw any
	if !utf8.Valid(data) || !validEscapes(data) {
		return s, errors.New("invalid UTF-8")
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return s, errors.New("invalid JSON")
	}
	if err := snapshotShape(raw); err != nil {
		return s, err
	}
	// JSON unmarshals numbers as float64; re-encoding normalizes e.g. 1.0 to 1.
	normalized, err := json.Marshal(raw)
	if err != nil {
		return s, errors.New("invalid JSON")
	}
	d := json.NewDecoder(bytes.NewReader(normalized))
	d.DisallowUnknownFields()
	if err = d.Decode(&s); err != nil {
		return s, errors.New("invalid snapshot fields")
	}
	if err = d.Decode(new(any)); err != io.EOF {
		return s, errors.New("trailing JSON")
	}
	return s, ValidateSnapshot(s)
}

// encoding/json otherwise silently replaces unpaired UTF-16 surrogate escapes.
func validEscapes(data []byte) bool {
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		if i+1 >= len(data) {
			return false
		}
		if data[i+1] != 'u' {
			i++
			continue
		}
		if i+6 > len(data) {
			return false
		}
		n, err := strconv.ParseUint(string(data[i+2:i+6]), 16, 16)
		if err != nil {
			return false
		}
		if n >= 0xDC00 && n <= 0xDFFF {
			return false
		}
		if n >= 0xD800 && n <= 0xDBFF {
			if i+12 > len(data) || data[i+6] != '\\' || data[i+7] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(data[i+8:i+12]), 16, 16)
			if err != nil || low < 0xDC00 || low > 0xDFFF {
				return false
			}
			i += 11
		} else {
			i += 5
		}
	}
	return true
}

func EncodeFields(fields ...string) []byte {
	var out []byte
	for _, field := range fields {
		out = binary.BigEndian.AppendUint32(out, uint32(len([]byte(field))))
		out = append(out, []byte(field)...)
	}
	return out
}
func Bucket(digest [32]byte) int64 {
	return int64(uint64(binary.BigEndian.Uint32(digest[:4])) * 10000 / 4294967296)
}
func HashDetails(s Scope, e Experiment, sub Subject) (map[string]any, error) {
	if !s.valid() || !validID(e.ExperimentID) || !validVersion(e.ExperimentVersion) || !validUnit(sub.Unit) || !validID(sub.SubjectID) {
		return nil, errors.New("invalid hash input")
	}
	input := EncodeFields("thinkpixel.xp.assignment.v1", s.OrganizationID, s.ProjectID, s.EnvironmentID, e.ExperimentID, strconv.FormatInt(e.ExperimentVersion, 10))
	hash := sha256.Sum256(input)
	salt := hex.EncodeToString(hash[:])
	result := map[string]any{"salt_input_hex": hex.EncodeToString(input), "salt": salt}
	for _, domain := range []string{"enrollment", "variant"} {
		data := EncodeFields(domain, salt, sub.Unit, sub.SubjectID)
		digest := sha256.Sum256(data)
		result[domain+"_input_hex"] = hex.EncodeToString(data)
		result[domain+"_hash"] = hex.EncodeToString(digest[:])
		result[domain+"_bucket"] = Bucket(digest)
	}
	return result, nil
}
func sortedVariants(vs []Variant) []Variant {
	out := append([]Variant(nil), vs...)
	sort.Slice(out, func(i, j int) bool { return out[i].VariantID < out[j].VariantID })
	return out
}
func VariantForBucket(vs []Variant, bucket int64) (Variant, error) {
	if bucket < 0 || bucket >= 10000 {
		return Variant{}, errors.New("invalid bucket")
	}
	var cumulative int64
	for _, v := range sortedVariants(vs) {
		cumulative += v.AllocationWeight
		if bucket < cumulative {
			return v, nil
		}
	}
	return Variant{}, errors.New("invalid allocation")
}

// Store implementations must atomically retain a fact and optional workflow pin.
// Resolve must be local; a remote lookup would violate the decision-path contract.
type Store interface {
	Resolve(Scope, Experiment, Subject, string, func() (Result, error)) (Result, error)
}
type MemoryStore struct {
	mu    sync.Mutex
	facts map[string]Assignment
	pins  map[string]Assignment
	ids   map[string]bool
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{facts: map[string]Assignment{}, pins: map[string]Assignment{}, ids: map[string]bool{}}
}
func (m *MemoryStore) Resolve(s Scope, e Experiment, sub Subject, workflow string, create func() (Result, error)) (Result, error) {
	prefix := []string{s.OrganizationID, s.ProjectID, s.EnvironmentID}
	key := string(EncodeFields(append(append([]string{}, prefix...), e.ExperimentID, strconv.FormatInt(e.ExperimentVersion, 10), sub.Unit, sub.SubjectID)...))
	pinKey := string(EncodeFields(append(append([]string{}, prefix...), workflow, e.ExperimentID)...))
	m.mu.Lock()
	defer m.mu.Unlock()
	a, found := m.pins[pinKey]
	if workflow == "" {
		found = false
	}
	if found && a.Subject != sub {
		return Result{}, errors.New("workflow subject mismatch")
	}
	if !found {
		a, found = m.facts[key]
	}
	if !found {
		r, err := create()
		if err != nil || r.Status != "assigned" {
			return r, err
		}
		if r.Assignment == nil {
			return Result{}, errors.New("missing assignment")
		}
		a = *r.Assignment
		idKey := string(EncodeFields(append(append([]string{}, prefix...), a.AssignmentID)...))
		if m.ids[idKey] {
			return Result{}, errors.New("assignment ID reuse")
		}
		m.ids[idKey] = true
		m.facts[key] = a
	}
	if workflow != "" {
		m.pins[pinKey] = a
	}
	return Result{Status: "assigned", Assignment: &a}, nil
}

type Eligibility func(ArtifactReference, Subject) (bool, error)
type Options struct {
	Store     Store
	Clock     func() string
	IDFactory func() string
}
type Client struct {
	mu          sync.RWMutex
	scope       Scope
	eligibility Eligibility
	store       Store
	clock       func() string
	id          func() string
	snapshot    *Snapshot
	history     map[string]Experiment
	versions    map[string]int64
	snapshotIDs map[string]bool
}

func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
func NewClient(s Scope, eligibility Eligibility, options Options) (*Client, error) {
	if !s.valid() || eligibility == nil {
		return nil, errors.New("invalid client configuration")
	}
	if options.Store == nil {
		options.Store = NewMemoryStore()
	}
	if options.Clock == nil {
		options.Clock = func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	}
	if options.IDFactory == nil {
		options.IDFactory = randomID
	}
	return &Client{scope: s, eligibility: eligibility, store: options.Store, clock: options.Clock, id: options.IDFactory, history: map[string]Experiment{}, versions: map[string]int64{}, snapshotIDs: map[string]bool{}}, nil
}
func (c *Client) RefreshJSON(data []byte) bool {
	s, err := ParseSnapshot(data)
	return err == nil && c.Refresh(s)
}
func (c *Client) RefreshFrom(loader func() ([]byte, error)) bool {
	data, err := loader()
	return err == nil && c.RefreshJSON(data)
}
func (c *Client) Refresh(s Snapshot) bool {
	if ValidateSnapshot(s) != nil {
		return false
	}
	s = clone(s)
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.Scope != c.scope {
		return false
	}
	if c.snapshot != nil && s.Revision <= c.snapshot.Revision {
		return equal(s, *c.snapshot)
	}
	if c.snapshotIDs[s.SnapshotID] {
		return false
	}
	for _, e := range s.Experiments {
		key := string(EncodeFields(e.ExperimentID, strconv.FormatInt(e.ExperimentVersion, 10)))
		identity := e
		identity.State = ""
		identity.TrafficBasisPoints = 0
		identity.Variants = sortedVariants(e.Variants)
		old, exists := c.history[key]
		if e.ExperimentVersion < c.versions[e.ExperimentID] || exists && !equal(old, identity) {
			return false
		}
	}
	for _, e := range s.Experiments {
		key := string(EncodeFields(e.ExperimentID, strconv.FormatInt(e.ExperimentVersion, 10)))
		identity := clone(e)
		identity.State = ""
		identity.TrafficBasisPoints = 0
		identity.Variants = sortedVariants(e.Variants)
		c.history[key] = identity
		c.versions[e.ExperimentID] = e.ExperimentVersion
	}
	c.snapshotIDs[s.SnapshotID] = true
	c.snapshot = &s
	return true
}
func (c *Client) Decide(experimentID string, sub Subject, purpose, workflow string) (Result, error) {
	if !validID(experimentID) || !validUnit(sub.Unit) || !validID(sub.SubjectID) || !validPurpose(purpose) || workflow != "" && !validID(workflow) || sub.Unit == "workflow_instance" && workflow != sub.SubjectID {
		return Result{}, errors.New("invalid decision input")
	}
	if purpose != "production" {
		return Result{Status: "excluded_purpose"}, nil
	}
	c.mu.RLock()
	s := c.snapshot
	c.mu.RUnlock()
	if s == nil {
		return Result{Status: "no_config"}, nil
	}
	var e *Experiment
	for i := range s.Experiments {
		if s.Experiments[i].ExperimentID == experimentID {
			e = &s.Experiments[i]
			break
		}
	}
	if e == nil {
		return Result{Status: "not_configured"}, nil
	}
	if e.State == "paused" {
		return Result{Status: "paused"}, nil
	}
	create := func() (Result, error) {
		if sub.Unit != e.RandomizationUnit {
			return Result{}, errors.New("subject unit mismatch")
		}
		eligible, err := c.eligibility(clone(e.Eligibility), sub)
		if err != nil {
			return Result{Status: "eligibility_error"}, nil
		}
		if !eligible {
			return Result{Status: "ineligible"}, nil
		}
		details, err := HashDetails(c.scope, *e, sub)
		if err != nil {
			return Result{}, err
		}
		if details["enrollment_bucket"].(int64) >= e.TrafficBasisPoints {
			return Result{Status: "not_enrolled"}, nil
		}
		v, err := VariantForBucket(e.Variants, details["variant_bucket"].(int64))
		if err != nil {
			return Result{}, err
		}
		aid, timestamp := c.id(), c.clock()
		// Accept lowercase t as RFC 3339 does, while always emitting the supplied time.
		normalized := []byte(timestamp)
		if len(normalized) > 10 {
			normalized[10] = 'T'
		}
		_, err = time.Parse(time.RFC3339Nano, string(normalized))
		if !validID(aid) || !timestampPattern.MatchString(timestamp) || err != nil {
			return Result{}, errors.New("invalid assignment metadata")
		}
		a := Assignment{aid, experimentID, e.ExperimentVersion, v.VariantID, sub, v.Pipeline, s.SnapshotID, timestamp}
		return Result{Status: "assigned", Assignment: &a}, nil
	}
	r, err := c.store.Resolve(c.scope, clone(*e), sub, workflow, create)
	if err != nil {
		return Result{Status: "state_error"}, nil
	}
	return r, nil
}
