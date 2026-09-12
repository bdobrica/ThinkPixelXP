package datasets

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"thinkpixelxp/contracts"
	store "thinkpixelxp/objectstore"
	"thinkpixelxp/objectstore/s3"
	xp "thinkpixelxp/sdk/go/assignment"
)

type memory struct {
	data map[store.Key][]byte
	puts int
	fail bool
}

func (m *memory) PutObject(_ context.Context, k store.Key, b []byte) error {
	m.puts++
	if m.fail {
		return store.ErrStorage
	}
	m.data[k] = append([]byte(nil), b...)
	return nil
}
func (m *memory) GetObject(_ context.Context, k store.Key) ([]byte, error) {
	b, ok := m.data[k]
	if !ok {
		return nil, store.ErrNotFound
	}
	return append([]byte(nil), b...), nil
}
func setup(t *testing.T) (Service, []byte, *memory) {
	t.Helper()
	b, err := os.ReadFile("../contracts/datasets/v1/draft.example.json")
	if err != nil {
		t.Fatal(err)
	}
	m := &memory{data: map[store.Key][]byte{{Family: "artifacts", Digest: store.Digest([]byte("{}"))}: []byte("{}")}}
	return Service{Scope: xp.Scope{OrganizationID: "demo", ProjectID: "experiment", EnvironmentID: "development"}, Blobs: m}, b, m
}
func TestSnapshotCreationRetentionAndIdentity(t *testing.T) {
	s, b, m := setup(t)
	ctx := context.Background()
	metadata, err := s.Create(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := s.Create(ctx, b)
	if err != nil || string(retry) != string(metadata) {
		t.Fatal("unstable creation", err)
	}
	if _, err := contracts.Validate(contracts.Control+"DatasetMetadata", metadata); err != nil {
		t.Fatal(err)
	}
	delete(m.data, store.Key{Family: "artifacts", Digest: store.Digest([]byte("{}"))})
	snapshot, err := s.Load(ctx, metadata)
	if err != nil {
		t.Fatal("fixture retention requires deleted source", err)
	}
	if len(snapshot["fixtures"].([]any)) != 1 {
		t.Fatal("missing retained fixture")
	}
	s.Scope.EnvironmentID = "foreign"
	if _, err := s.Load(ctx, metadata); err == nil {
		t.Fatal("foreign metadata accepted")
	}
}
func TestInvalidDraftsNeverWrite(t *testing.T) {
	mutations := []func(map[string]any){
		func(m map[string]any) { m["schema_version"] = "2.0.0" },
		func(m map[string]any) { m["unknown"] = true },
		func(m map[string]any) { m["scenarios"] = append(m["scenarios"].([]any), m["scenarios"].([]any)[0]) },
		func(m map[string]any) { m["scope"].(map[string]any)["environment_id"] = "foreign" },
	}
	for _, field := range []string{"max_turns", "max_tool_calls", "trial_count"} {
		mutations = append(mutations, func(m map[string]any) { m["scenarios"].([]any)[0].(map[string]any)[field] = -1 })
	}
	mutations = append(mutations, func(m map[string]any) {
		m["scenarios"].([]any)[0].(map[string]any)["max_cost"].(map[string]any)["micros"] = 0.1
	})
	for _, mutate := range mutations {
		s, b, m := setup(t)
		var draft map[string]any
		json.Unmarshal(b, &draft)
		mutate(draft)
		b, _ = json.Marshal(draft)
		if _, err := s.Create(context.Background(), b); err == nil || m.puts != 0 {
			t.Fatal("invalid draft stored")
		}
	}
}
func TestCorruptionAndIncompleteBundles(t *testing.T) {
	s, b, m := setup(t)
	metadata, err := s.Create(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.Load(context.Background(), metadata)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(map[string]any){
		func(m map[string]any) { m["fixtures"] = []any{} },
		func(m map[string]any) { m["fixtures"].([]any)[0].(map[string]any)["bytes_base64"] = "YmFk" },
		func(m map[string]any) { m["fixtures"] = append(m["fixtures"].([]any), m["fixtures"].([]any)[0]) },
	} {
		raw, _ := json.Marshal(snapshot)
		var copy map[string]any
		json.Unmarshal(raw, &copy)
		mutate(copy)
		raw, _ = json.Marshal(copy)
		if _, err := Decode(s.Scope, xp.ArtifactReference{Digest: store.Digest(raw), MediaType: MediaType}, raw); err == nil {
			t.Fatal("invalid fixture closure accepted")
		}
	}
	for key := range m.data {
		m.data[key] = []byte("corrupt")
	}
	if _, err := s.Load(context.Background(), metadata); err == nil {
		t.Fatal("corrupt snapshot accepted")
	}
}
func TestStorageFailureAndMissingFixture(t *testing.T) {
	s, b, m := setup(t)
	m.fail = true
	if _, err := s.Create(context.Background(), b); err != ErrStorage {
		t.Fatal(err)
	}
	s, b, m = setup(t)
	m.data = map[store.Key][]byte{}
	if _, err := s.Create(context.Background(), b); err != ErrStorage || m.puts != 0 {
		t.Fatal(err)
	}
}

func TestLocatorRemovalMetadataBindingAndCancellation(t *testing.T) {
	s, b, m := setup(t)
	var draft map[string]any
	json.Unmarshal(b, &draft)
	draft["scenarios"].([]any)[0].(map[string]any)["initial_state"].(map[string]any)["locator"] = "https://untrusted.invalid/never-fetch"
	b, _ = json.Marshal(draft)
	metadata, err := s.Create(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.Load(context.Background(), metadata)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snapshot["scenarios"].([]any)[0].(map[string]any)["initial_state"].(map[string]any)["locator"]; ok {
		t.Fatal("locator retained")
	}
	var record map[string]any
	json.Unmarshal(metadata, &record)
	record["dataset_id"] = "other"
	bad, _ := json.Marshal(record)
	if _, err := s.Load(context.Background(), bad); err == nil {
		t.Fatal("metadata identity mismatch accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := m.puts
	if _, err := s.Create(ctx, b); err != context.Canceled || m.puts != before {
		t.Fatal("canceled build wrote data", err)
	}
}

func TestBoundedInputAndExactDigest(t *testing.T) {
	s, b, m := setup(t)
	if _, err := s.Create(context.Background(), make([]byte, MaxBytes+1)); err != ErrInvalid || m.puts != 0 {
		t.Fatal("unbounded draft accepted")
	}
	for k := range m.data {
		m.data[k] = []byte("bad")
	}
	if _, err := s.Create(context.Background(), b); err != ErrInvalid || m.puts != 0 {
		t.Fatal("corrupt source fixture stored", err)
	}
}
func TestRustFS(t *testing.T) {
	if os.Getenv("XP_TEST_DATASETS") != "1" {
		t.Skip("disposable RustFS gate only")
	}
	s, b, _ := setup(t)
	client, err := s3.FromEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	blobs, err := client.ForScope(s.Scope)
	if err != nil {
		t.Fatal(err)
	}
	s.Blobs = blobs
	if err := blobs.PutObject(context.Background(), store.Key{Family: "artifacts", Digest: store.Digest([]byte("{}"))}, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	metadata, err := s.Create(context.Background(), b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(context.Background(), metadata); err != nil {
		t.Fatal(err)
	}
}
