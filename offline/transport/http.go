// Package transport adapts the offline workflow to the scoped XP APIs and the
// operator's independently authorized runtime adapter.
package transport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	cp "thinkpixelxp/controlplane"
	"thinkpixelxp/datasets"
	xp "thinkpixelxp/sdk/go/assignment"
)

var bearer = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

type Endpoint struct {
	base    string
	token   string
	http    *http.Client
	timeout time.Duration
}

// New accepts an operator-owned service origin. The loopback option is for
// local deployments. Credentials cannot follow redirects or ambient proxies.
func New(base, token string, timeout time.Duration, allowLoopback bool) (*Endpoint, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.RawPath != "" || u.Path != "" && u.Path != "/" || timeout <= 0 || !bearer.MatchString(token) {
		return nil, errors.New("invalid offline HTTP endpoint or credential")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && allowLoopback && net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, errors.New("offline endpoint requires HTTPS or explicitly allowed literal loopback HTTP")
	}
	client := &http.Client{
		Transport:     &http.Transport{ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return &Endpoint{base: u.Scheme + "://" + u.Host, token: token, timeout: timeout, http: client}, nil
}

func (e *Endpoint) Get(ctx context.Context, scope xp.Scope, kind cp.Kind, id string, version int64) ([]byte, error) {
	if !cp.ValidScope(scope) || !cp.ValidID(id) || version < 1 || version > 2147483647 {
		return nil, errors.New("invalid registry reference")
	}
	switch kind {
	case cp.Datasets, cp.Pipelines, cp.Evaluators:
	default:
		return nil, errors.New("unsupported offline registry collection")
	}
	path := "/v1/organizations/" + scope.OrganizationID + "/projects/" + scope.ProjectID + "/environments/" + scope.EnvironmentID +
		"/" + string(kind) + "/" + id + "/" + strconv.FormatInt(version, 10)
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	return e.call(ctx, http.MethodGet, path, nil, http.StatusOK)
}

func (e *Endpoint) Execute(ctx context.Context, trial []byte) ([]byte, error) {
	// The runner applies the independent per-trial deadline to this call.
	return e.call(ctx, http.MethodPost, "/v1/offline-trials", trial, http.StatusOK)
}

func (e *Endpoint) Publish(ctx context.Context, envelope []byte) error {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	_, err := e.call(ctx, http.MethodPost, "/v1/events", envelope, http.StatusAccepted)
	return err
}

func (e *Endpoint) call(ctx context.Context, method, path string, body []byte, want int) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, e.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid offline HTTP request")
	}
	req.Header.Set("Authorization", "Bearer "+e.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := e.http.Do(req)
	if err != nil {
		return nil, errors.New("offline HTTP request unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode != want {
		return nil, errors.New("offline HTTP request returned status " + strconv.Itoa(response.StatusCode))
	}
	if want == http.StatusAccepted {
		return nil, nil
	}
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return nil, errors.New("offline HTTP response must be JSON")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, datasets.MaxBytes+1))
	if err != nil || len(data) > datasets.MaxBytes {
		return nil, errors.New("offline HTTP response unavailable or too large")
	}
	return data, nil
}
