package transport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"thinkpixelxp/offline/judge"
)

// Jev calls an operator-authorized System One endpoint with a dedicated token.
// It sends one binary choice and verifies the returned immutable model revision.
type Jev struct {
	endpoint *Endpoint
	path     string
}

func NewJev(endpointURL, token string, timeout time.Duration, allowLoopback bool) (Jev, error) {
	u, err := url.Parse(endpointURL)
	if err != nil || u.RawPath != "" || strings.HasPrefix(u.Path, "//") {
		return Jev{}, errors.New("invalid Jev endpoint URL")
	}
	path := u.EscapedPath()
	if path == "" || path == "/" {
		path = "/v1/systemone"
	}
	u.Path = ""
	endpoint, err := New(u.String(), token, timeout, allowLoopback)
	if err != nil {
		return Jev{}, err
	}
	return Jev{endpoint: endpoint, path: path}, nil
}

var jevRevision = regexp.MustCompile(`^jev-[0-9]+\.[0-9]+\.[0-9]+$`)

func (j Jev) ValidateBinding(binding judge.Binding) error {
	if (binding.Adapter != "thinkpixel-xp-jev-binary" && binding.Adapter != judge.TreeAdapter) ||
		binding.Version != "1.0.0" || !jevRevision.MatchString(binding.Model) {
		return errors.New("judge binding requires a supported Jev adapter and an exact model revision")
	}
	return nil
}

func (j Jev) Judge(ctx context.Context, request judge.Request) (bool, error) {
	body, err := json.Marshal(map[string]any{
		"model": request.Model,
		"state": map[string]string{"evidence": request.Evidence, "answer": request.Answer},
		"questions": map[string]any{
			"resolution": map[string]any{
				"type": "choice", "instructions": request.Question,
				"criteria": map[string]string{"pass": request.Pass, "fail": request.Fail},
			},
		},
	})
	if err != nil {
		return false, errors.New("could not encode judge request")
	}
	ctx, cancel := context.WithTimeout(ctx, j.endpoint.timeout)
	defer cancel()
	response, _, err := j.endpoint.request(ctx, http.MethodPost, j.path, body, http.StatusOK, judge.MaxArtifactBytes, true)
	if err != nil {
		return false, err
	}
	var result struct {
		Model   string `json:"model"`
		Answers map[string]struct {
			Type   string `json:"type"`
			Choice string `json:"choice"`
		} `json:"answers"`
	}
	if err := json.Unmarshal(response, &result); err != nil || result.Model != request.Model || len(result.Answers) != 1 {
		return false, errors.New("judge response model or answers mismatch")
	}
	answer := result.Answers["resolution"]
	if answer.Type != "choice" || answer.Choice != "pass" && answer.Choice != "fail" {
		return false, errors.New("judge response is not a binary choice")
	}
	return answer.Choice == "pass", nil
}
