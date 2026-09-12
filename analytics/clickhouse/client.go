// Package clickhouse is a replaceable, scope-bound HTTP adapter. It targets a
// single ClickHouse server, not eventually consistent replicas or distributed SQL.
package clickhouse

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"thinkpixelxp/analytics"
	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

var ErrUnavailable = errors.New("analytical storage unavailable")
var ErrConflict = errors.New("analytical generation lineage conflict")

//go:embed migrations/*.sql
var migrations embed.FS

type Options struct {
	Endpoint, Database, Username, Password string
	Scope                                  xp.Scope
	AllowLoopback                          bool
}
type Client struct {
	options Options
	url     *url.URL
	http    *http.Client
	mu      sync.Mutex
}

func New(o Options) (*Client, error) {
	u, err := url.Parse(o.Endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || !backbone.ValidScope(o.Scope) || !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`).MatchString(o.Database) {
		return nil, analytics.ErrInvalid
	}
	local := o.AllowLoopback && net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) || !local && (o.Username == "" || o.Password == "") {
		return nil, analytics.ErrInvalid
	}
	if local && o.Username == "" {
		o.Username = "default"
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Client{options: o, url: u, http: &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) Close() { c.http.CloseIdleConnections() }

const maxResponse = 64 << 20

func (c *Client) execute(ctx context.Context, sql string, params map[string]string, data []byte) ([]byte, error) {
	u := *c.url
	q := u.Query()
	q.Set("database", c.options.Database)
	q.Set("wait_end_of_query", "1")
	q.Set("async_insert", "0")
	q.Set("output_format_json_quote_64bit_integers", "0")
	for k, v := range params {
		q.Set("param_"+k, v)
	}
	var body []byte
	if data == nil {
		body = []byte(sql)
	} else {
		q.Set("query", sql)
		body = data
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, ErrUnavailable
	}
	req.SetBasicAuth(c.options.Username, c.options.Password)
	response, err := c.http.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer response.Body.Close()
	b, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil || len(b) > maxResponse || response.StatusCode != 200 || response.Header.Get("X-ClickHouse-Exception-Code") != "" {
		return nil, ErrUnavailable
	}
	return b, nil
}

// Migrate runs only additive versioned DDL in an operator-created database.
func (c *Client) Migrate(ctx context.Context) error {
	b, _ := migrations.ReadFile("migrations/001_analytics.sql")
	for _, statement := range strings.Split(string(b), ";") {
		if strings.TrimSpace(statement) != "" {
			if result, err := c.execute(ctx, statement, nil, nil); err != nil || len(bytes.TrimSpace(result)) != 0 {
				if err == nil {
					return ErrUnavailable
				}
				return err
			}
		}
	}
	return nil
}
func (c *Client) params() map[string]string {
	return map[string]string{"org": c.options.Scope.OrganizationID, "project": c.options.Scope.ProjectID, "env": c.options.Scope.EnvironmentID}
}

const scopeFilter = "organization_id={org:String} AND project_id={project:String} AND environment_id={env:String}"

type Generation = analytics.Generation

var _ analytics.Query = (*Client)(nil)
var _ analytics.Sink = (*Client)(nil)

func (c *Client) latest(ctx context.Context) (Generation, error) {
	b, err := c.execute(ctx, "SELECT revision,generation,source_digest FROM generations_v1 FINAL WHERE "+scopeFilter+" ORDER BY revision DESC,generation LIMIT 2 FORMAT JSONEachRow", c.params(), nil)
	if err != nil {
		return Generation{}, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	var out, other Generation
	if err = d.Decode(&out); err == io.EOF {
		return out, nil
	} else if err != nil {
		return out, ErrUnavailable
	}
	if err = d.Decode(&other); err != nil && err != io.EOF {
		return out, ErrUnavailable
	}
	if other.Revision == out.Revision {
		return out, ErrConflict
	}
	return out, nil
}
func (c *Client) insert(ctx context.Context, table string, rows []analytics.Row) error {
	var b bytes.Buffer
	flush := func() error {
		if b.Len() == 0 {
			return nil
		}
		result, err := c.execute(ctx, "INSERT INTO "+table+" FORMAT JSONEachRow", nil, b.Bytes())
		if err == nil && len(bytes.TrimSpace(result)) != 0 {
			err = ErrUnavailable
		}
		b.Reset()
		return err
	}
	for _, row := range rows {
		data, err := json.Marshal(row)
		if err != nil {
			return analytics.ErrInvalid
		}
		if b.Len()+len(data) > 1<<20 {
			if err = flush(); err != nil {
				return err
			}
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	return flush()
}

// Publish writes immutable generation rows first and publishes the marker last.
// One durable ledger/exporter owner per scope is required. FINAL is used on reads;
// broker/block dedup windows and background merges are not correctness boundaries.
func (c *Client) Publish(ctx context.Context, p ledger.Projection) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p.Scope != c.options.Scope {
		return analytics.ErrInvalid
	}
	batch, err := analytics.Build(p)
	if err != nil {
		return err
	}
	old, err := c.latest(ctx)
	if err != nil {
		return err
	}
	if old.Revision > p.Revision || old.Revision == p.Revision && old.Generation != batch.Generation {
		return ErrConflict
	}
	if old.Revision == p.Revision {
		return nil
	}
	for _, table := range analytics.TableNames() {
		if err = c.insert(ctx, table, batch.Tables[table]); err != nil {
			return err
		}
	}
	row := analytics.Row{"organization_id": p.Scope.OrganizationID, "project_id": p.Scope.ProjectID, "environment_id": p.Scope.EnvironmentID, "revision": p.Revision, "generation": batch.Generation, "source_digest": p.SourceDigest}
	return c.insert(ctx, "generations_v1", []analytics.Row{row})
}

// Report binds all rows to one complete generation. Rows use exact JSON numbers;
// unit/fact columns retain their unchanged versioned ledger JSON representations.
type Report = analytics.Report

func (c *Client) Read(ctx context.Context, scope xp.Scope, table string) (Report, error) {
	allowed := false
	for _, name := range analytics.TableNames() {
		if table == name {
			allowed = true
		}
	}
	if scope != c.options.Scope || !allowed {
		return Report{}, analytics.ErrInvalid
	}
	g, err := c.latest(ctx)
	out := Report{SchemaVersion: "1.0.0", Provisional: true, Table: table, Generation: g, Rows: []json.RawMessage{}}
	if err != nil || g.Revision == 0 {
		return out, err
	}
	params := c.params()
	params["generation"] = g.Generation
	b, err := c.execute(ctx, "SELECT * FROM "+table+" FINAL WHERE "+scopeFilter+" AND generation={generation:String} ORDER BY row_id LIMIT 10001 FORMAT JSONEachRow", params, nil)
	if err != nil {
		return out, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	for {
		var row json.RawMessage
		err = d.Decode(&row)
		if err == io.EOF {
			break
		}
		if err != nil {
			return Report{}, ErrUnavailable
		}
		out.Rows = append(out.Rows, row)
	}
	if len(out.Rows) > 10000 {
		return Report{}, ledger.ErrCapacity
	}
	return out, nil
}

// TraceAssignments performs a scoped SQL drill-down over valid event links and
// valid assignment facts in the same committed generation, deduplicating IDs.
func (c *Client) TraceAssignments(ctx context.Context, scope xp.Scope, traceID string) (Generation, []ledger.Fact, error) {
	b, _ := json.Marshal(map[string]string{"trace_id": traceID})
	if scope != c.options.Scope {
		return Generation{}, nil, analytics.ErrInvalid
	}
	if _, err := contracts.Validate(contracts.Semantic+"TraceCorrelation", b); err != nil {
		return Generation{}, nil, analytics.ErrInvalid
	}
	g, err := c.latest(ctx)
	if err != nil || g.Revision == 0 {
		return g, []ledger.Fact{}, err
	}
	params := c.params()
	params["generation"] = g.Generation
	params["trace"] = traceID
	sql := "SELECT fact FROM facts_v1 FINAL WHERE " + scopeFilter + " AND generation={generation:String} AND state='valid' AND event_kind='assignment' AND assignment_id IN (SELECT assignment_id FROM traces_v1 FINAL WHERE " + scopeFilter + " AND generation={generation:String} AND state='valid' AND trace_id={trace:String}) ORDER BY assignment_id,event_id LIMIT 10001 FORMAT JSONEachRow"
	b, err = c.execute(ctx, sql, params, nil)
	if err != nil {
		return g, nil, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	out := []ledger.Fact{}
	seen := map[string]bool{}
	count := 0
	for {
		var row struct {
			Fact string `json:"fact"`
		}
		err = d.Decode(&row)
		if err == io.EOF {
			break
		}
		if err != nil {
			return g, nil, ErrUnavailable
		}
		count++
		if count > 10000 {
			return g, nil, ledger.ErrCapacity
		}
		var f ledger.Fact
		if json.Unmarshal([]byte(row.Fact), &f) != nil {
			return g, nil, ErrUnavailable
		}
		if !seen[f.AssignmentID] {
			out = append(out, f)
			seen[f.AssignmentID] = true
		}
	}
	return g, out, nil
}
