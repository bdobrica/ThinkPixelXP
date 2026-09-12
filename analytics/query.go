package analytics

import (
	"context"
	"encoding/json"

	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

type Generation struct {
	Revision     uint64 `json:"revision"`
	Generation   string `json:"generation"`
	SourceDigest string `json:"source_digest"`
}

// Report binds every row to one completed generation. Typed record JSON strings
// retain the existing ledger contracts; counters are exact JSON integers.
type Report struct {
	SchemaVersion string `json:"schema_version"`
	Provisional   bool   `json:"provisional"`
	Table         string `json:"table"`
	Generation
	Rows []json.RawMessage `json:"rows"`
}

// Query requires a separately authorized scope; adapters never derive authority
// from trace IDs, query filters or diagnostic experiment context.
type Query interface {
	Read(context.Context, xp.Scope, string) (Report, error)
	TraceAssignments(context.Context, xp.Scope, string) (Generation, []ledger.Fact, error)
}
