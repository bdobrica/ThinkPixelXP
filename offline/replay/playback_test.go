package replay

import (
	"errors"
	"testing"

	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
)

func TestPlaybackCoverageBoundaries(t *testing.T) {
	dataset := objectstore.Digest([]byte("snapshot"))
	body := []byte(`{
		"schema_version":"1.2.0",
		"scope":{"organization_id":"org","project_id":"project","environment_id":"test"},
		"dataset_digest":"` + dataset + `","scenario_id":"scenario",
		"interactions":[{"tool_id":"tool","tool_version":"1","arguments":{"value":9007199254740993},"response":{"value":1.0}}]
	}`)
	ref := xp.ArtifactReference{Digest: objectstore.Digest(body), MediaType: MediaType}
	scenario := Scenario{Scope: xp.Scope{OrganizationID: "org", ProjectID: "project", EnvironmentID: "test"}, DatasetDigest: dataset, ID: "scenario"}
	open := func(t *testing.T) *Playback {
		t.Helper()
		cursor, err := Load(scenario, ref, body, 1)
		if err != nil {
			t.Fatal(err)
		}
		return cursor
	}
	t.Run("ending before the first call", func(t *testing.T) {
		if err := open(t).Complete(); !errors.Is(err, ErrDiverged) {
			t.Fatalf("unfinished recording: %v", err)
		}
	})
	t.Run("extra call after an exact match", func(t *testing.T) {
		cursor := open(t)
		response, err := cursor.Call("tool", "1", []byte(`{"value":9007199254740993.0}`))
		if err != nil || string(response) != `{"value":1.0}` {
			t.Fatalf("matching call: %s (%v)", response, err)
		}
		if response, err := cursor.Call("tool", "1", []byte(`{"value":9007199254740993}`)); response != nil || !errors.Is(err, ErrDiverged) {
			t.Fatalf("exhausted recording: %s (%v)", response, err)
		}
	})
	t.Run("divergence cannot be cleared with a retry", func(t *testing.T) {
		cursor := open(t)
		for _, arguments := range []string{`{"value":9007199254740992}`, `{"value":9007199254740993}`} {
			if response, err := cursor.Call("tool", "1", []byte(arguments)); response != nil || !errors.Is(err, ErrDiverged) {
				t.Fatalf("diverged call: %s (%v)", response, err)
			}
		}
	})
}
