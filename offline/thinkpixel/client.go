package thinkpixel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.opentelemetry.io/otel/propagation"
)

// Service is an independently authenticated, operator-selected API origin.
type Service struct {
	origin, token string
	client        *http.Client
}

func NewService(origin, token string, allowLoopback bool) (*Service, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" ||
		u.ForceQuery || u.Fragment != "" || !validToken(token) ||
		(u.Scheme != "https" && !(allowLoopback && u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, errors.New("invalid runtime service origin or credential")
	}
	return &Service{origin: u.String(), token: token, client: &http.Client{
		Transport:     &http.Transport{ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func validToken(token string) bool {
	return len(token) >= 16 && len(token) <= 8192 &&
		strings.IndexFunc(token, func(r rune) bool { return r < '!' || r > '~' }) < 0
}

func (s *Service) request(ctx context.Context, method, path, key, version, accept string, body any) (*http.Response, error) {
	var input io.Reader
	if body != nil {
		var raw bytes.Buffer
		enc := json.NewEncoder(&raw)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(body); err != nil {
			return nil, err
		}
		input = &raw
	}
	req, err := http.NewRequestWithContext(ctx, method, s.origin+path, input)
	if err != nil {
		return nil, errors.New("invalid runtime service request")
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if version != "" {
		req.Header.Set("If-Match", version)
	}
	if method == http.MethodPost && strings.HasPrefix(path, "/v1/sessions/") && strings.HasSuffix(path, "/executions") {
		carrier := propagation.MapCarrier{}
		propagation.TraceContext{}.Inject(ctx, carrier)
		if parent := carrier.Get("traceparent"); parent != "" {
			req.Header.Set("Traceparent", parent)
		}
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, errors.New("runtime service unavailable")
	}
	return res, nil
}

func (s *Service) read(ctx context.Context, method, path, key, version string, body any, status int, result any) error {
	_, err := s.readResponse(ctx, method, path, key, version, body, status, result)
	return err
}

func (s *Service) readResponse(ctx context.Context, method, path, key, version string, body any, status int, result any) (http.Header, error) {
	res, err := s.request(ctx, method, path, key, version, "application/json", body)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != status {
		return nil, errors.New("runtime service refused request")
	}
	if result == nil {
		return res.Header, nil
	}
	media, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return nil, errors.New("invalid runtime service response type")
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, result) != nil {
		return nil, errors.New("invalid runtime service response")
	}
	return res.Header, nil
}

type event struct {
	Type       string          `json:"type"`
	Session    string          `json:"session_id"`
	Execution  string          `json:"execution_id"`
	Attempt    string          `json:"attempt_id"`
	Version    uint64          `json:"aggregate_version"`
	Source     string          `json:"source"`
	OccurredAt time.Time       `json:"occurred_at"`
	Payload    json.RawMessage `json:"payload"`
}

func (s *Service) events(ctx context.Context, path string, accept func(event) (bool, error)) error {
	res, err := s.request(ctx, http.MethodGet, path, "", "", "text/event-stream", nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	media, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || media != "text/event-stream" || res.StatusCode != http.StatusOK {
		return errors.New("runtime event history unavailable")
	}
	scanner := bufio.NewScanner(io.LimitReader(res.Body, 2<<20))
	scanner.Buffer(make([]byte, 4096), 256<<10)
	for scanner.Scan() {
		line, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var e event
		if json.Unmarshal([]byte(line), &e) != nil {
			return errors.New("invalid runtime event")
		}
		done, err := accept(e)
		if done || err != nil {
			return err
		}
	}
	return errors.New("runtime event stream ended without confirmation")
}
