package s3

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	store "thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
)

var testScope = xp.Scope{OrganizationID: "synthetic-org", ProjectID: "synthetic-project", EnvironmentID: "test"}

func testClient(t *testing.T, handler http.HandlerFunc, change func(*Config)) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := Config{Bucket: "xp-test", Region: "us-east-1", Endpoint: server.URL, PathStyle: true, AllowLoopbackHTTP: true, Credentials: credentials.NewStaticCredentialsProvider("synthetic-access", "synthetic-secret-not-a-credential", "")}
	if change != nil {
		change(&c)
	}
	client, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestValidationAndRetentionBeforeNetwork(t *testing.T) {
	var calls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) }, nil)
	s, _ := c.ForScope(testScope)
	k := store.Key{Family: "artifacts", Digest: store.Digest([]byte("good"))}
	if err := s.PutObject(context.Background(), k, []byte("bad")); err != store.ErrIntegrity {
		t.Fatal(err)
	}
	if err := s.DeleteObject(context.Background(), k); err != store.ErrRetention {
		t.Fatal(err)
	}
	if _, err := s.ListObjects(context.Background(), "artifacts", "../", 10, ""); err != store.ErrInvalid {
		t.Fatal(err)
	}
	if _, err := s.PresignGet(context.Background(), k, 6*time.Minute); err != store.ErrInvalid {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid or unauthorized request reached backend")
	}
	for _, endpoint := range []string{"http://example.com", "http://localhost:9000", "https://user:secret@example.com", "https://example.com/path", "https://example.com/?token=secret", "https://example.com/#fragment", "file:///tmp/test"} {
		cfg := c.config
		cfg.Endpoint = endpoint
		if _, err := New(cfg); err == nil {
			t.Fatal("unsafe endpoint accepted")
		}
	}
}

func TestProvisioningRefusesExistingBucket(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "HEAD" {
			t.Error("existing bucket was mutated")
		}
		w.WriteHeader(http.StatusOK)
	}, nil)
	if err := c.CreateBucket(context.Background()); err != store.ErrInvalid {
		t.Fatal(err)
	}
}

func TestImmutableRetryAndVerifiedRead(t *testing.T) {
	body := []byte("synthetic immutable artifact\n")
	k := store.Key{Family: "artifacts", Digest: store.Digest(body)}
	physical, _ := store.ObjectKey(testScope, k)
	var puts atomic.Int32
	var corrupt atomic.Bool
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/xp-test/"+physical {
			t.Error("wrong scoped key")
		}
		switch r.Method {
		case "PUT":
			if r.Header.Get("If-None-Match") != "*" || r.Header.Get("X-Amz-Checksum-Sha256") == "" || r.Header.Get("Authorization") == "" {
				t.Error("missing immutable/checksum/signed request")
			}
			b, _ := io.ReadAll(r.Body)
			if string(b) != string(body) {
				t.Error("upload changed bytes")
			}
			if puts.Add(1) > 1 {
				w.WriteHeader(412)
				fmt.Fprint(w, `<Error><Code>PreconditionFailed</Code></Error>`)
			}
		case "GET":
			if corrupt.Load() {
				fmt.Fprint(w, "corrupted")
				return
			}
			w.Write(body)
		}
	}, nil)
	s, _ := c.ForScope(testScope)
	for range 2 {
		if err := s.PutObject(context.Background(), k, body); err != nil {
			t.Fatal(err)
		}
	}
	b, err := s.GetObject(context.Background(), k)
	if err != nil || string(b) != string(body) {
		t.Fatal(err)
	}
	corrupt.Store(true)
	if b, err := s.GetObject(context.Background(), k); err != store.ErrIntegrity || b != nil {
		t.Fatal("unverified bytes exposed", err)
	}
	if err := s.PutObject(context.Background(), k, body); err != store.ErrIntegrity {
		t.Fatal("corrupt existing object accepted", err)
	}
}

func TestBackendErrorsAreRedactedAndNotMissing(t *testing.T) {
	for _, tc := range []struct {
		code int
		xml  string
		want error
	}{{404, "NoSuchKey", store.ErrNotFound}, {403, "AccessDenied", store.ErrStorage}, {404, "NoSuchBucket", store.ErrStorage}} {
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.code)
			fmt.Fprintf(w, "<Error><Code>%s</Code><Message>sensitive-backend-message</Message></Error>", tc.xml)
		}, nil)
		s, _ := c.ForScope(testScope)
		_, err := s.GetObject(context.Background(), store.Key{Family: "artifacts", Digest: store.Digest(nil)})
		if err != tc.want {
			t.Fatal(err)
		}
	}
}

func TestBoundedReadAndForeignListing(t *testing.T) {
	k := store.Key{Family: "artifacts", Digest: store.Digest([]byte("long"))}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("list-type") == "2" {
			fmt.Fprint(w, `<ListBucketResult><Contents><Key>foreign/artifact</Key><Size>1</Size></Contents></ListBucketResult>`)
			return
		}
		fmt.Fprint(w, "long")
	}, func(c *Config) { c.MaxBytes = 2 })
	s, _ := c.ForScope(testScope)
	if b, err := s.GetObject(context.Background(), k); b != nil || err != store.ErrIntegrity {
		t.Fatal(err)
	}
	if _, err := s.ListObjects(context.Background(), "artifacts", "", 10, "foreign-cursor"); err != store.ErrIntegrity {
		t.Fatal(err)
	}
}

func TestCredentialFileBoundary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential")
	for _, value := range []string{"", "one\ntwo", strings.Repeat("x", 8193)} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := secretFile(path); err != store.ErrInvalid {
			t.Fatal("invalid secret file accepted")
		}
	}
	if err := os.WriteFile(path, []byte("synthetic\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if value, err := secretFile(path); err != nil || value != "synthetic" {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := secretFile(path); err != store.ErrInvalid {
		t.Fatal("public credential file accepted")
	}
}

func TestRedirectNotFollowedAndLeaseReleasedOnFailure(t *testing.T) {
	var leaked atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1) }))
	defer foreign.Close()
	k := store.Key{Family: "artifacts", Digest: store.Digest(nil)}
	retention := &testRetention{scope: testScope, allowed: map[store.Key]bool{k: true}}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, foreign.URL, http.StatusTemporaryRedirect)
	}, func(c *Config) { c.Retention = retention })
	s, _ := c.ForScope(testScope)
	if _, err := s.GetObject(context.Background(), k); err != store.ErrStorage {
		t.Fatal(err)
	}
	if err := s.DeleteObject(context.Background(), k); err != store.ErrStorage {
		t.Fatal(err)
	}
	if leaked.Load() != 0 || retention.released != 1 {
		t.Fatal("redirect followed or retention lease leaked")
	}
}

// testRetention authorizes only exact synthetic keys in this test's random scope.
// Production needs a live-reference/hold-aware lease, never this test implementation.
type testRetention struct {
	scope    xp.Scope
	allowed  map[store.Key]bool
	released int
}

func (r *testRetention) AcquireDelete(_ context.Context, s xp.Scope, k store.Key) (func(), error) {
	if s != r.scope || !r.allowed[k] {
		return nil, store.ErrRetention
	}
	return func() { r.released++ }, nil
}

func TestCompatibility(t *testing.T) {
	if os.Getenv("XP_TEST_S3") != "1" {
		t.Skip("set XP_TEST_S3=1 with an explicitly dedicated S3 test bucket")
	}
	c, err := FromEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	scope := xp.Scope{OrganizationID: "xp-compat-" + hex.EncodeToString(random[:]), ProjectID: "synthetic", EnvironmentID: "test"}
	retention := &testRetention{scope: scope, allowed: map[store.Key]bool{}}
	cleanupConfig := c.config
	cleanupConfig.Retention = retention
	gc, err := New(cleanupConfig)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := c.ForScope(scope)
	deletions, _ := gc.ForScope(scope)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var keys []store.Key
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, k := range keys {
			if err := deletions.DeleteObject(ctx, k); err != nil {
				t.Error("synthetic object cleanup failed", err)
			}
		}
	})
	for i := 0; i < 3; i++ {
		body := []byte(fmt.Sprintf("synthetic compatibility object %d\n", i))
		k := store.Key{Family: "artifacts", Digest: store.Digest(body)}
		keys = append(keys, k)
		retention.allowed[k] = true
		for range 2 {
			if err := s.PutObject(ctx, k, body); err != nil {
				t.Fatal("immutable upload/retry", err)
			}
		}
		got, err := s.GetObject(ctx, k)
		if err != nil || string(got) != string(body) {
			t.Fatal("verified read", err)
		}
		info, err := s.HeadObject(ctx, k)
		if err != nil || info.Key != k || info.Size != int64(len(body)) {
			t.Fatal("head", err)
		}
	}
	seen := map[store.Key]bool{}
	// Exercise the backend's actual precondition, not just an identical retry
	// that an unsafe overwrite implementation could also appear to pass.
	physical, _ := store.ObjectKey(scope, keys[0])
	_, err = c.api.PutObject(ctx, &awss3.PutObjectInput{Bucket: aws.String(c.config.Bucket), Key: aws.String(physical), Body: bytes.NewReader([]byte("synthetic conflicting bytes")), IfNoneMatch: aws.String("*")})
	var conflict smithy.APIError
	if !errors.As(err, &conflict) || conflict.ErrorCode() != "PreconditionFailed" {
		t.Fatal("backend did not enforce conditional creation")
	}
	if got, err := s.GetObject(ctx, keys[0]); err != nil || store.Digest(got) != keys[0].Digest {
		t.Fatal("conditional creation changed existing bytes", err)
	}
	cursor := ""
	for pageNo := 0; ; pageNo++ {
		if pageNo > 3 {
			t.Fatal("pagination did not terminate")
		}
		page, err := s.ListObjects(ctx, "artifacts", "", 1, cursor)
		if err != nil {
			t.Fatal("list", err)
		}
		for _, info := range page.Objects {
			if seen[info.Key] {
				t.Fatal("duplicate listing")
			}
			seen[info.Key] = true
		}
		cursor = page.Next
		if cursor == "" {
			break
		}
	}
	if len(seen) != len(keys) {
		t.Fatal("incomplete listing")
	}
	page, err := s.ListObjects(ctx, "artifacts", strings.TrimPrefix(keys[0].Digest, "sha256:"), 10, "")
	if err != nil || len(page.Objects) != 1 || page.Objects[0].Key != keys[0] {
		t.Fatal("prefix filter", err)
	}
	foreign := scope
	foreign.EnvironmentID = "other"
	other, _ := c.ForScope(foreign)
	if _, err := other.GetObject(ctx, keys[0]); err != store.ErrNotFound {
		t.Fatal("tenant isolation", err)
	}
	if page, err := other.ListObjects(ctx, "artifacts", "", 10, ""); err != nil || len(page.Objects) != 0 {
		t.Fatal("tenant list isolation", err)
	}
	url, err := s.PresignGet(ctx, keys[0], time.Minute)
	if err != nil {
		t.Fatal("presign", err)
	}
	// Do not print URL or HTTP errors: both can contain bearer credentials.
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	httpClient := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := httpClient.Do(request)
	if err != nil {
		t.Fatal("signed GET failed")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1024))
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || store.Digest(body) != keys[0].Digest {
		t.Fatal("signed GET integrity/status")
	}
	if err := s.DeleteObject(ctx, keys[0]); !errors.Is(err, store.ErrRetention) {
		t.Fatal("default deletion allowed")
	}
	if err := deletions.DeleteObject(ctx, keys[0]); err != nil {
		t.Fatal("authorized deletion", err)
	}
	if retention.released != 1 {
		t.Fatal("retention lease not released")
	}
	if _, err := s.HeadObject(ctx, keys[0]); err != store.ErrNotFound {
		t.Fatal("deleted object still available", err)
	}
}
