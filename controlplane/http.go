package controlplane

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	xp "thinkpixelxp/sdk/go/assignment"
)

var ErrUnauthorized = errors.New("unauthorized")
var ErrForbidden = errors.New("forbidden")

type Authorizer interface {
	Authorize(*http.Request, xp.Scope, bool) (string, error)
}
type Principal struct {
	ActorID string   `json:"actor_id"`
	Scope   xp.Scope `json:"scope"`
	Write   bool     `json:"write"`
}

// Tokens stores only digests of bearer credentials. Construct outside untrusted state.
type Tokens map[[32]byte]Principal

func (t Tokens) Authorize(r *http.Request, scope xp.Scope, write bool) (string, error) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return "", ErrUnauthorized
	}
	p, ok := t[sha256.Sum256([]byte(strings.TrimPrefix(header, "Bearer ")))]
	if !ok {
		return "", ErrUnauthorized
	}
	if p.Scope != scope || write && !p.Write || !ValidID(p.ActorID) {
		return "", ErrForbidden
	}
	return p.ActorID, nil
}

type Handler struct {
	Service        *Service
	Auth           Authorizer
	Preview        *AnalysisPreview
	LatencyWriters Tokens
	TraceUIURL     string
}

func ETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"sha256:` + hex.EncodeToString(sum[:]) + `"`
}
func writeError(w http.ResponseWriter, err error) {
	status, code := http.StatusInternalServerError, "internal_error"
	switch {
	case errors.Is(err, ErrInvalid):
		status, code = 400, "invalid_request"
	case errors.Is(err, ErrNotFound):
		status, code = 404, "not_found"
	case errors.Is(err, ErrConflict):
		status, code = 409, "version_conflict"
	case errors.Is(err, ErrArtifact):
		status, code = 422, "artifact_verification_failed"
	case errors.Is(err, ErrUnauthorized):
		status, code = 401, "unauthorized"
	case errors.Is(err, ErrForbidden):
		status, code = 403, "forbidden"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if serveExperimentView(w, r, h.TraceUIURL) {
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 7 || parts[0] != "v1" || parts[1] != "organizations" || parts[3] != "projects" || parts[5] != "environments" {
		http.NotFound(w, r)
		return
	}
	scope := xp.Scope{OrganizationID: parts[2], ProjectID: parts[4], EnvironmentID: parts[6]}
	if !ValidScope(scope) {
		writeError(w, ErrInvalid)
		return
	}
	writeLatency := len(parts) == 8 && parts[7] == "serving-latency" && r.Method == http.MethodPost
	auth := h.Auth
	if writeLatency {
		auth = h.LatencyWriters
	}
	if auth == nil {
		writeError(w, ErrUnauthorized)
		return
	}
	actor, err := auth.Authorize(r, scope, r.Method != http.MethodGet)
	if err != nil {
		writeError(w, err)
		return
	}
	var out []byte
	if len(parts) == 7 && r.Method == http.MethodPut {
		err = h.Service.CreateScope(r.Context(), scope, actor)
	} else if len(parts) >= 8 && r.Method == http.MethodGet {
		switch {
		case len(parts) == 8 && parts[7] == "snapshot":
			out, err = h.Service.Snapshot(r.Context(), scope, "")
		case len(parts) == 9 && parts[7] == "snapshots" && ValidID(parts[8]):
			out, err = h.Service.Snapshot(r.Context(), scope, parts[8])
		case len(parts) == 8 && parts[7] == "audit":
			var a []Audit
			a, err = h.Service.Audits(r.Context(), scope)
			if err == nil {
				out, err = json.Marshal(a)
			}
		case len(parts) == 8 && parts[7] == "experiments":
			w.Header().Set("Cache-Control", "no-store")
			var experiments []ExperimentSummary
			experiments, err = h.Service.ListExperiments(r.Context(), scope)
			if err == nil {
				out, err = json.Marshal(experiments)
			}
		case len(parts) == 9 && parts[7] == "experiments":
			out, err = h.Service.Get(r.Context(), scope, Experiments, parts[8], 0)
		case len(parts) == 11 && parts[7] == "iterations" &&
			(parts[10] == "preview" || parts[10] == "evidence" || parts[10] == "audit" || parts[10] == "serving-latency" ||
				parts[10] == "serving-failures" || parts[10] == "serving-executions"):
			w.Header().Set("Cache-Control", "no-store")
			var v int64
			v, err = strconv.ParseInt(parts[9], 10, 32)
			switch {
			case err != nil || v <= 0 || !ValidID(parts[8]):
				err = ErrInvalid
			case parts[10] == "preview":
				out, err = h.Preview.get(r.Context(), h.Service, scope, parts[8], v)
			case parts[10] == "evidence":
				out, err = h.Preview.evidencePage(r.Context(), h.Service, scope, parts[8], v, r.URL.Query().Get("after"))
			case parts[10] == "audit":
				var records []Audit
				records, err = h.Service.audits(r.Context(), scope, parts[8], v)
				if err == nil {
					out, err = json.Marshal(records)
				}
			case parts[10] == "serving-failures":
				query := r.URL.Query()
				out, err = h.Service.servingFailures(r.Context(), scope, parts[8], v, query.Get("variant_id"), query.Get("after"))
			case parts[10] == "serving-executions":
				query := r.URL.Query()
				var page servingExecutionPage
				page, err = h.Service.servingExecutions(r.Context(), scope, parts[8], v, query.Get("variant_id"), query.Get("outcome"), query.Get("after"))
				if err == nil {
					out, err = json.Marshal(page)
				}
			default:
				out, err = h.Service.servingLatency(r.Context(), scope, parts[8], v, r.URL.Query().Get("schema_version"))
			}
		case len(parts) == 10 && parts[7] != "experiments":
			var v int64
			v, err = strconv.ParseInt(parts[9], 10, 32)
			if err == nil && v > 0 {
				out, err = h.Service.Get(r.Context(), scope, Kind(parts[7]), parts[8], v)
			} else {
				err = ErrInvalid
			}
		default:
			err = ErrNotFound
		}
	} else if len(parts) == 8 && r.Method == http.MethodPost || len(parts) == 10 && parts[7] == "experiments" && parts[9] == "state" && r.Method == http.MethodPut {
		mediaType, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaErr != nil || mediaType != "application/json" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		limit := int64(1024 * 1024)
		if writeLatency {
			limit = 4 << 10
		}
		body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		if e != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		if writeLatency {
			err = h.Service.recordServingLatency(r.Context(), scope, body)
		} else if len(parts) == 8 {
			err = h.Service.Publish(r.Context(), scope, Kind(parts[7]), body, actor)
		} else {
			err = h.Service.SetOperational(r.Context(), scope, parts[8], body, actor)
		}
	} else {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if parts[7] == "snapshot" || parts[7] == "snapshots" {
		etag := ETag(out)
		w.Header().Set("ETag", etag)
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}
