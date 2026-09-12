// Package ledger reconciles immutable evidence into rebuildable analysis units.
package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"thinkpixelxp/backbone"
	xp "thinkpixelxp/sdk/go/assignment"
)

var (
	ErrMissing   = errors.New("ledger reference unavailable")
	ErrReference = errors.New("ledger reference invalid or changed")
	ErrCapacity  = errors.New("ledger projection capacity reached")
	ErrStorage   = errors.New("ledger projection storage unavailable")
)

// Source returns a consistent, bounded raw inbox snapshot, never a partial scan.
type Source interface {
	Snapshot(context.Context, int, int64) ([]backbone.Record, error)
	Scope() xp.Scope
}
type Reference struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int64  `json:"version"`
	Body    []byte `json:"body_base64"`
}

// Registry returns published wire documents. "snapshots" uses version zero;
// "workflows" is runtime-owned and append-only, not an XP registry publication.
type Registry interface {
	Get(context.Context, xp.Scope, string, string, int64) ([]byte, error)
}
type Artifacts interface {
	Read(context.Context, xp.Scope, xp.ArtifactReference) ([]byte, error)
}

type Fact struct {
	EventID           string          `json:"event_id"`
	Kind              string          `json:"kind"`
	State             string          `json:"state"`
	Reason            string          `json:"reason,omitempty"`
	Envelope          json.RawMessage `json:"envelope"`
	ReceivedAt        string          `json:"received_at"`
	AssignmentID      string          `json:"assignment_id,omitempty"`
	ExperimentID      string          `json:"experiment_id,omitempty"`
	ExperimentVersion int64           `json:"experiment_version,omitempty"`
	Subject           *xp.Subject     `json:"subject,omitempty"`
	VariantID         string          `json:"variant_id,omitempty"`
}
type Rational struct {
	Numerator   string `json:"numerator"`
	Denominator string `json:"denominator"`
}
type Measurement struct {
	MetricID      string    `json:"metric_id"`
	MetricVersion int64     `json:"metric_version"`
	State         string    `json:"state"` // observed, zero, missing, pending
	Boolean       *bool     `json:"boolean,omitempty"`
	Number        *Rational `json:"number,omitempty"`
	EventIDs      []string  `json:"event_ids"`
}
type Unit struct {
	ExperimentID      string        `json:"experiment_id"`
	ExperimentVersion int64         `json:"experiment_version"`
	Subject           xp.Subject    `json:"subject"`
	AssignmentID      string        `json:"assignment_id"`
	VariantID         string        `json:"variant_id"`
	AssignedAt        string        `json:"assigned_at"`
	Weight            int           `json:"weight"`
	ExposureIDs       []string      `json:"exposure_event_ids"`
	DeviationIDs      []string      `json:"deviation_event_ids"`
	Measurements      []Measurement `json:"measurements"`
}
type Projection struct {
	SchemaVersion string      `json:"schema_version"`
	Scope         xp.Scope    `json:"scope"`
	Revision      uint64      `json:"revision"`
	SourceDigest  string      `json:"source_digest"`
	Facts         []Fact      `json:"facts"`
	Units         []Unit      `json:"units"`
	References    []Reference `json:"references"`
}

type Repository interface {
	Load() (Projection, error)
	Commit(context.Context, Projection) error
}
