// Package s3 implements the blob port with the standard S3 API, not RustFS APIs.
package s3

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	store "thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
)

type Config struct {
	Bucket, Region, Endpoint     string
	Credentials                  aws.CredentialsProvider
	PathStyle, AllowLoopbackHTTP bool
	MaxBytes                     int64
	Retention                    store.Retention
}

type Client struct {
	api    *awss3.Client
	config Config
}
type Store struct {
	client *Client
	scope  xp.Scope
}

var _ store.Store = (*Store)(nil)
var _ store.SignedReader = (*Store)(nil)
var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)
var regionName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// New uses explicit credentials/region only, with no ambient endpoint discovery,
// redirects or proxies. Custom endpoints are trusted operator configuration.
func New(c Config) (*Client, error) {
	if !bucketName.MatchString(c.Bucket) || !regionName.MatchString(c.Region) || c.Credentials == nil {
		return nil, store.ErrInvalid
	}
	if c.MaxBytes == 0 {
		c.MaxBytes = store.DefaultMaxBytes
	}
	if c.MaxBytes < 1 || c.MaxBytes > 256<<20 {
		return nil, store.ErrInvalid
	}
	if c.Endpoint != "" {
		u, err := url.Parse(c.Endpoint)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "" {
			return nil, store.ErrInvalid
		}
		if u.Scheme != "https" {
			ip := net.ParseIP(u.Hostname())
			if u.Scheme != "http" || !c.AllowLoopbackHTTP || ip == nil || !ip.IsLoopback() {
				return nil, store.ErrInvalid
			}
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	httpClient := &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	api := awss3.NewFromConfig(aws.Config{Region: c.Region, Credentials: c.Credentials, HTTPClient: httpClient, RetryMaxAttempts: 3}, func(o *awss3.Options) {
		o.UsePathStyle = c.PathStyle
		if c.Endpoint != "" {
			o.BaseEndpoint = aws.String(c.Endpoint)
		}
	})
	return &Client{api: api, config: c}, nil
}

func (c *Client) ForScope(scope xp.Scope) (*Store, error) {
	if !store.ValidScope(scope) {
		return nil, store.ErrInvalid
	}
	return &Store{client: c, scope: scope}, nil
}

// CreateBucket is explicit provisioning, never invoked by reads or service startup.
// Existing buckets are not adopted automatically; verify ownership separately.
func (c *Client) CreateBucket(ctx context.Context) error {
	// Some providers give repeated CreateBucket special legacy behavior. Refuse
	// existing or inaccessible buckets instead of treating creation as an upsert.
	_, err := c.api.HeadBucket(ctx, &awss3.HeadBucketInput{Bucket: aws.String(c.config.Bucket)})
	if err == nil {
		return store.ErrInvalid
	}
	var api smithy.APIError
	if !errors.As(err, &api) || (api.ErrorCode() != "NotFound" && api.ErrorCode() != "NoSuchBucket") {
		return classify(err)
	}
	in := &awss3.CreateBucketInput{Bucket: aws.String(c.config.Bucket)}
	if c.config.Region != "us-east-1" {
		in.CreateBucketConfiguration = &types.CreateBucketConfiguration{LocationConstraint: types.BucketLocationConstraint(c.config.Region)}
	}
	_, err = c.api.CreateBucket(ctx, in)
	return classify(err)
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	var api smithy.APIError
	if errors.As(err, &api) && (api.ErrorCode() == "NoSuchKey" || api.ErrorCode() == "NotFound") {
		return store.ErrNotFound
	}
	// Do not return SDK errors containing endpoints, signed headers or payloads.
	return store.ErrStorage
}

func (s *Store) PutObject(ctx context.Context, k store.Key, b []byte) error {
	key, err := store.ObjectKey(s.scope, k)
	if err != nil {
		return err
	}
	if int64(len(b)) > s.client.config.MaxBytes || store.Digest(b) != k.Digest {
		return store.ErrIntegrity
	}
	sum, _ := hex.DecodeString(strings.TrimPrefix(k.Digest, "sha256:"))
	_, err = s.client.api.PutObject(ctx, &awss3.PutObjectInput{Bucket: aws.String(s.client.config.Bucket), Key: aws.String(key), Body: bytes.NewReader(b), ContentLength: aws.Int64(int64(len(b))), ContentType: aws.String("application/octet-stream"), ChecksumSHA256: aws.String(base64.StdEncoding.EncodeToString(sum)), IfNoneMatch: aws.String("*")})
	var api smithy.APIError
	if errors.As(err, &api) && api.ErrorCode() == "PreconditionFailed" {
		// A lost acknowledgement or identical retry is safe only after verification.
		_, err = s.GetObject(ctx, k)
		return err
	}
	return classify(err)
}

func (s *Store) GetObject(ctx context.Context, k store.Key) ([]byte, error) {
	key, err := store.ObjectKey(s.scope, k)
	if err != nil {
		return nil, err
	}
	out, err := s.client.api.GetObject(ctx, &awss3.GetObjectInput{Bucket: aws.String(s.client.config.Bucket), Key: aws.String(key)})
	if err != nil {
		return nil, classify(err)
	}
	defer out.Body.Close()
	if out.ContentLength != nil && *out.ContentLength > s.client.config.MaxBytes {
		return nil, store.ErrIntegrity
	}
	b, err := io.ReadAll(io.LimitReader(out.Body, s.client.config.MaxBytes+1))
	if err != nil {
		return nil, classify(err)
	}
	if int64(len(b)) > s.client.config.MaxBytes || store.Digest(b) != k.Digest {
		return nil, store.ErrIntegrity
	}
	return b, nil
}

func (s *Store) HeadObject(ctx context.Context, k store.Key) (store.Info, error) {
	key, err := store.ObjectKey(s.scope, k)
	if err != nil {
		return store.Info{}, err
	}
	out, err := s.client.api.HeadObject(ctx, &awss3.HeadObjectInput{Bucket: aws.String(s.client.config.Bucket), Key: aws.String(key)})
	if err != nil {
		return store.Info{}, classify(err)
	}
	if out.ContentLength == nil || *out.ContentLength < 0 || *out.ContentLength > s.client.config.MaxBytes {
		return store.Info{}, store.ErrIntegrity
	}
	return store.Info{Key: k, Size: *out.ContentLength}, nil
}

func (s *Store) DeleteObject(ctx context.Context, k store.Key) error {
	key, err := store.ObjectKey(s.scope, k)
	if err != nil {
		return err
	}
	if s.client.config.Retention == nil {
		return store.ErrRetention
	}
	release, err := s.client.config.Retention.AcquireDelete(ctx, s.scope, k)
	if err != nil || release == nil {
		return store.ErrRetention
	}
	defer release()
	_, err = s.client.api.DeleteObject(ctx, &awss3.DeleteObjectInput{Bucket: aws.String(s.client.config.Bucket), Key: aws.String(key)})
	return classify(err)
}

// ListObjects lists one family and lowercase digest prefix. Backend cursors are
// opaque pagination hints, never authority; every returned key is checked again.
func (s *Store) ListObjects(ctx context.Context, family, digestPrefix string, limit int, cursor string) (store.Page, error) {
	prefix, err := store.Prefix(s.scope, family, digestPrefix)
	if err != nil || limit < 1 || limit > 1000 || len(cursor) > 8192 {
		return store.Page{}, store.ErrInvalid
	}
	in := &awss3.ListObjectsV2Input{Bucket: aws.String(s.client.config.Bucket), Prefix: aws.String(prefix), MaxKeys: aws.Int32(int32(limit))}
	if cursor != "" {
		in.ContinuationToken = aws.String(cursor)
	}
	out, err := s.client.api.ListObjectsV2(ctx, in)
	if err != nil {
		return store.Page{}, classify(err)
	}
	page := store.Page{Objects: make([]store.Info, 0, len(out.Contents))}
	base, _ := store.Prefix(s.scope, family, "")
	if len(out.Contents) > limit {
		return store.Page{}, store.ErrStorage
	}
	for _, item := range out.Contents {
		key := aws.ToString(item.Key)
		k := store.Key{Family: family, Digest: "sha256:" + strings.TrimPrefix(key, base)}
		if !strings.HasPrefix(key, prefix) || !store.ValidKey(k) || item.Size == nil || *item.Size < 0 || *item.Size > s.client.config.MaxBytes {
			return store.Page{}, store.ErrIntegrity
		}
		page.Objects = append(page.Objects, store.Info{Key: k, Size: *item.Size})
	}
	if aws.ToBool(out.IsTruncated) {
		page.Next = aws.ToString(out.NextContinuationToken)
		if page.Next == "" || page.Next == cursor || len(page.Next) > 8192 {
			return store.Page{}, store.ErrStorage
		}
	}
	return page, nil
}

func (s *Store) PresignGet(ctx context.Context, k store.Key, ttl time.Duration) (string, error) {
	key, err := store.ObjectKey(s.scope, k)
	if err != nil || ttl < time.Second || ttl > 5*time.Minute {
		return "", store.ErrInvalid
	}
	out, err := awss3.NewPresignClient(s.client.api).PresignGetObject(ctx, &awss3.GetObjectInput{Bucket: aws.String(s.client.config.Bucket), Key: aws.String(key)}, func(o *awss3.PresignOptions) { o.Expires = ttl })
	if err != nil {
		return "", classify(err)
	}
	return out.URL, nil
}
