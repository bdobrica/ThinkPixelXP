package backbone

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	xp "thinkpixelxp/sdk/go/assignment"
)

type Authorizer interface {
	Authorize(*http.Request, xp.Scope, bool) (string, error)
}
type Outbox interface {
	Enqueue(context.Context, []byte) error
}

// Handler binds one trusted scope. Auth returns the authenticated producer ID,
// never a value copied from the submitted event. 202 means durable local custody.
type Handler struct {
	Scope  xp.Scope
	Auth   Authorizer
	Outbox Outbox
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/v1/events" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return
	}
	if h.Auth == nil {
		w.WriteHeader(401)
		return
	}
	producer, err := h.Auth.Authorize(r, h.Scope, true)
	if err != nil {
		w.WriteHeader(403)
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		w.WriteHeader(415)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxEventBytes))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	e, err := Parse(body)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	if e.scope != h.Scope || e.producer != producer {
		w.WriteHeader(403)
		return
	}
	if h.Outbox == nil {
		w.WriteHeader(503)
		return
	}
	err = h.Outbox.Enqueue(r.Context(), body)
	switch {
	case err == nil:
		w.WriteHeader(202)
	case errors.Is(err, ErrConflict):
		w.WriteHeader(409)
	case errors.Is(err, ErrInvalid):
		w.WriteHeader(400)
	default:
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(503)
	}
}
