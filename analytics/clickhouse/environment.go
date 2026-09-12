package clickhouse

import (
	"encoding/json"
	"io"
	"os"

	"thinkpixelxp/analytics"
	xp "thinkpixelxp/sdk/go/assignment"
)

// FromEnvironment loads operator-owned connection configuration. Credentials are
// read from an external file, never an evidence envelope or experiment context.
func FromEnvironment(scope xp.Scope) (*Client, error) {
	o := Options{Endpoint: os.Getenv("XP_CLICKHOUSE_URL"), Database: os.Getenv("XP_CLICKHOUSE_DATABASE"), Scope: scope, AllowLoopback: os.Getenv("XP_ALLOW_LOOPBACK_CLICKHOUSE") == "1"}
	if o.Database == "" {
		o.Database = "xp_analytics"
	}
	path := os.Getenv("XP_CLICKHOUSE_CREDENTIALS_FILE")
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return nil, analytics.ErrInvalid
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 16385))
		if err != nil || len(b) > 16384 {
			return nil, analytics.ErrInvalid
		}
		var credentials struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if json.Unmarshal(b, &credentials) != nil {
			return nil, analytics.ErrInvalid
		}
		o.Username = credentials.Username
		o.Password = credentials.Password
	}
	return New(o)
}
