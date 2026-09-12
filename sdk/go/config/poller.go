// Package config refreshes the primary Go SDK outside the production decision path.
package config

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"sync"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

type Cache interface {
	Load(string) ([]byte, error)
	Save(string, []byte) error
}
type Options struct {
	Endpoint          string
	HTTPClient        *http.Client
	Token             func(context.Context) (string, error)
	Cache             Cache
	CacheKey          []byte
	AllowLoopbackHTTP bool
}
type Poller struct {
	mu      sync.Mutex
	client  *xp.Client
	http    *http.Client
	options Options
	etag    string
}
type cached struct {
	Version string `json:"version"`
	Source  string `json:"source"`
	Body    []byte `json:"body"`
	MAC     string `json:"mac"`
}

func New(client *xp.Client, o Options) (*Poller, error) {
	u, err := url.Parse(o.Endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return nil, errors.New("invalid snapshot endpoint")
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !o.AllowLoopbackHTTP || ip == nil || !ip.IsLoopback() {
			return nil, errors.New("HTTPS endpoint required")
		}
	}
	if client == nil || o.Token == nil || o.Cache == nil || len(o.CacheKey) < 32 {
		return nil, errors.New("invalid poller configuration")
	}
	h := http.Client{Timeout: 10 * time.Second}
	if o.HTTPClient != nil {
		h = *o.HTTPClient
		if h.Timeout == 0 {
			h.Timeout = 10 * time.Second
		}
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("snapshot redirects are disabled") }
	o.CacheKey = append([]byte(nil), o.CacheKey...)
	return &Poller{client: client, http: &h, options: o}, nil
}
func etag(b []byte) string { h := sha256.Sum256(b); return `"sha256:` + hex.EncodeToString(h[:]) + `"` }
func (p *Poller) mac(body []byte) string {
	h := hmac.New(sha256.New, p.options.CacheKey)
	h.Write(xp.EncodeFields("thinkpixel.xp.snapshot-cache.v1", p.options.Endpoint))
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}
func (p *Poller) cacheID() string {
	h := sha256.Sum256([]byte(p.options.Endpoint))
	return "snapshot:" + hex.EncodeToString(h[:])
}

// Bootstrap verifies cached bytes before giving them to the scope-bound SDK.
func (p *Poller) Bootstrap() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	data, err := p.options.Cache.Load(p.cacheID())
	if err != nil || len(data) == 0 {
		return errors.New("snapshot cache unavailable")
	}
	var c cached
	if json.Unmarshal(data, &c) != nil || c.Version != "1.0.0" || c.Source != p.options.Endpoint || !hmac.Equal([]byte(c.MAC), []byte(p.mac(c.Body))) {
		return errors.New("snapshot cache authentication failed")
	}
	if !p.client.RefreshJSON(c.Body) {
		return errors.New("cached snapshot rejected")
	}
	p.etag = etag(c.Body)
	return nil
}

// Poll performs one authenticated conditional fetch; failure retains accepted config.
func (p *Poller) Poll(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	token, err := p.options.Token(ctx)
	if err != nil || token == "" {
		return errors.New("snapshot credential unavailable")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.options.Endpoint, nil)
	if err != nil {
		return errors.New("invalid snapshot request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if p.etag != "" {
		req.Header.Set("If-None-Match", p.etag)
	}
	response, err := p.http.Do(req)
	if err != nil {
		return errors.New("snapshot fetch failed")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotModified {
		if p.etag == "" || response.Header.Get("ETag") != p.etag {
			return errors.New("invalid conditional response")
		}
		return nil
	}
	if response.StatusCode != http.StatusOK {
		return errors.New("snapshot fetch rejected")
	}
	mediaType, _, mediaErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if mediaErr != nil || mediaType != "application/json" {
		return errors.New("invalid snapshot media type")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 8*1024*1024+1))
	if err != nil || len(body) > 8*1024*1024 || response.Header.Get("ETag") != etag(body) {
		return errors.New("invalid snapshot response")
	}
	if !p.client.RefreshJSON(body) {
		return errors.New("snapshot rejected")
	}
	if etag(body) == p.etag {
		return nil
	}
	encoded, err := json.Marshal(cached{Version: "1.0.0", Source: p.options.Endpoint, Body: body, MAC: p.mac(body)})
	if err != nil {
		return errors.New("snapshot encoding failed")
	}
	if err = p.options.Cache.Save(p.cacheID(), encoded); err != nil {
		return errors.New("snapshot cache persistence failed")
	}
	p.etag = etag(body)
	return nil
}

// Run polls immediately and periodically until cancellation. Errors are sanitized.
func (p *Poller) Run(ctx context.Context, interval time.Duration, onError func(error)) error {
	if interval <= 0 {
		return errors.New("positive polling interval required")
	}
	timer := time.NewTicker(interval)
	defer timer.Stop()
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := p.Poll(ctx); err != nil && onError != nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
}
