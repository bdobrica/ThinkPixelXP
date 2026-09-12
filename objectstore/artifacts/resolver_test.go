package artifacts

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials"
	cp "thinkpixelxp/controlplane"
	store "thinkpixelxp/objectstore"
	"thinkpixelxp/objectstore/s3"
	xp "thinkpixelxp/sdk/go/assignment"
)

func TestScopedResolutionIgnoresLocator(t *testing.T) {
	body := []byte("synthetic artifact\n")
	scope := xp.Scope{OrganizationID: "org", ProjectID: "project", EnvironmentID: "test"}
	key := store.Key{Family: "artifacts", Digest: store.Digest(body)}
	physical, _ := store.ObjectKey(scope, key)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/xp-test/"+physical {
			w.WriteHeader(404)
			io.WriteString(w, `<Error><Code>NoSuchKey</Code></Error>`)
			return
		}
		w.Write(body)
	}))
	defer server.Close()
	client, err := s3.New(s3.Config{Bucket: "xp-test", Region: "us-east-1", Endpoint: server.URL, PathStyle: true, AllowLoopbackHTTP: true, Credentials: credentials.NewStaticCredentialsProvider("synthetic", "synthetic-not-a-real-secret", "")})
	if err != nil {
		t.Fatal(err)
	}
	r := Resolver{Client: client}
	locator := "https://untrusted.invalid/do-not-fetch"
	ref := xp.ArtifactReference{Digest: key.Digest, MediaType: "text/plain", Locator: &locator}
	f, err := r.Open(context.Background(), scope, ref)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(got) != string(body) {
		t.Fatal(err)
	}
	scope.EnvironmentID = "foreign"
	if _, err := r.Open(context.Background(), scope, ref); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("foreign artifact resolved", err)
	}
}

func TestEnvironmentKeepsDirectoryDefaultAndFailsClosed(t *testing.T) {
	t.Setenv("XP_ARTIFACT_BACKEND", "")
	t.Setenv("XP_ARTIFACT_ROOT", t.TempDir())
	r, err := FromEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.(cp.DirectoryArtifacts); !ok {
		t.Fatal("default backend changed")
	}
	t.Setenv("XP_ARTIFACT_BACKEND", "unknown")
	if _, err := FromEnvironment(); err == nil {
		t.Fatal("unknown backend accepted")
	}
	t.Setenv("XP_ARTIFACT_BACKEND", "s3")
	t.Setenv("XP_S3_ACCESS_KEY_FILE", "")
	if _, err := FromEnvironment(); err == nil {
		t.Fatal("S3 failure fell back to directory")
	}
}
