// Package contracts embeds and validates the published wire schemas offline.
package contracts

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"github.com/dlclark/regexp2"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

//go:embed v1/semantic.schema.json assignment/v1/snapshot.schema.json control/v1/*.schema.json ledger/v1/*.schema.json telemetry/v1/*.schema.json statistics/v1/*.schema.json breakers/v1/*.schema.json datasets/v1/*.schema.json offline/v1/*.schema.json shadow/v1/*.schema.json
var Files embed.FS

const Semantic = "urn:thinkpixel:xp:contracts:1.0.0#/$defs/"
const Control = "urn:thinkpixel:xp:control:1.0.0#/$defs/"

var mu sync.Mutex
var compiled = map[string]*jsonschema.Schema{}

type offlineLoader struct{}

func (offlineLoader) Load(string) (any, error) { return nil, errors.New("unregistered schema") }

type schemaRegexp struct {
	*regexp2.Regexp
	positive *regexp.Regexp
}

func (r schemaRegexp) MatchString(s string) bool {
	// These published ASCII patterns have a linear-time positive fast path.
	// Dense projections repeat them thousands of times; a scheduler/timeout
	// clock must not turn a valid short identifier into a schema mismatch.
	// All negatives still use the ECMAScript engine, preserving its semantics
	// (including anchor behavior). Other patterns, e.g. lookahead, are unchanged.
	if r.positive != nil && r.positive.MatchString(s) {
		return true
	}
	ok, err := r.Regexp.MatchString(s)
	return err == nil && ok
}
func regexEngine(pattern string) (jsonschema.Regexp, error) {
	r, err := regexp2.Compile(pattern, regexp2.ECMAScript)
	if err != nil {
		return nil, err
	}
	r.MatchTimeout = 100 * time.Millisecond
	var positive *regexp.Regexp
	switch pattern {
	case `^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`, `Z$`, `^sha256:[0-9a-f]{64}$`, `^(0|-?[1-9][0-9]*)$`, `^[1-9][0-9]*$`:
		positive = regexp.MustCompile(pattern)
	}
	return schemaRegexp{Regexp: r, positive: positive}, nil
}
func normalize(value any) any {
	switch v := value.(type) {
	case json.Number:
		if n, ok := new(big.Rat).SetString(string(v)); ok && n.IsInt() {
			return json.Number(n.Num().String())
		}
		return v
	case map[string]any:
		for k, child := range v {
			v[k] = normalize(child)
		}
	case []any:
		for i, child := range v {
			v[i] = normalize(child)
		}
	}
	return value
}

// Reject ambiguous member names and invalid Unicode before encoding/json can
// replace an unpaired surrogate with U+FFFD or discard a duplicate field.
func strictJSON(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		if i+1 >= len(data) {
			return false
		}
		if data[i+1] != 'u' {
			i++
			continue
		}
		if i+6 > len(data) {
			return false
		}
		n, err := strconv.ParseUint(string(data[i+2:i+6]), 16, 16)
		if err != nil {
			return false
		}
		if n >= 0xdc00 && n <= 0xdfff {
			return false
		}
		if n >= 0xd800 && n <= 0xdbff {
			if i+12 > len(data) || data[i+6] != '\\' || data[i+7] != 'u' {
				return false
			}
			low, err := strconv.ParseUint(string(data[i+8:i+12]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 11
		} else {
			i += 5
		}
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var value func() bool
	value = func() bool {
		t, err := d.Token()
		if err != nil {
			return false
		}
		delimiter, ok := t.(json.Delim)
		if !ok {
			return true
		}
		if delimiter == '{' {
			seen := map[string]bool{}
			for d.More() {
				key, err := d.Token()
				name, ok := key.(string)
				if err != nil || !ok || seen[name] {
					return false
				}
				seen[name] = true
				if !value() {
					return false
				}
			}
		} else if delimiter == '[' {
			for d.More() {
				if !value() {
					return false
				}
			}
		} else {
			return false
		}
		_, err = d.Token()
		return err == nil
	}
	return value()
}

// Validate returns a normalized JSON object. Errors contain no input payload.
func Validate(schemaID string, data []byte) (map[string]any, error) {
	if !strictJSON(data) {
		return nil, errors.New("invalid document")
	}
	mu.Lock()
	s, ok := compiled[schemaID]
	if !ok {
		c := jsonschema.NewCompiler()
		c.DefaultDraft(jsonschema.Draft2020)
		c.AssertFormat()
		c.UseRegexpEngine(regexEngine)
		c.UseLoader(offlineLoader{})
		for _, path := range []string{"v1/semantic.schema.json", "assignment/v1/snapshot.schema.json", "control/v1/control.schema.json", "control/v1/serving-latency.schema.json", "control/v1/serving-latency-1.1.schema.json", "control/v1/serving-latency-1.2.schema.json", "control/v1/serving-latency-1.3.schema.json", "control/v1/serving-executions.schema.json", "ledger/v1/projection.schema.json", "ledger/v1/source-mapping.schema.json", "telemetry/v1/context.schema.json", "statistics/v1/plan.schema.json", "statistics/v1/result.schema.json", "breakers/v1/breakers.schema.json", "breakers/v1/serving.schema.json", "breakers/v1/eligibility.schema.json", "breakers/v1/governed.schema.json", "datasets/v1/dataset.schema.json", "offline/v1/offline.schema.json", "offline/v1/offline-1.1.schema.json", "offline/v1/offline-1.2.schema.json", "offline/v1/offline-1.3.schema.json", "offline/v1/final-state-field-1.0.schema.json", "offline/v1/tool-call-count-1.0.schema.json", "offline/v1/trial-cost-1.0.schema.json", "offline/v1/trial-latency-1.0.schema.json", "offline/v1/trajectory-summary-1.0.schema.json", "offline/v1/judge-1.0.schema.json", "offline/v1/judge-tree-1.0.schema.json", "shadow/v1/shadow.schema.json", "shadow/v1/session.schema.json", "shadow/v1/workspace.schema.json", "shadow/v1/diagnostics.schema.json"} {
			b, _ := Files.ReadFile(path)
			var doc map[string]any
			if json.Unmarshal(b, &doc) != nil {
				mu.Unlock()
				return nil, errors.New("invalid embedded schema")
			}
			if err := c.AddResource(doc["$id"].(string), doc); err != nil {
				mu.Unlock()
				return nil, errors.New("schema registration failed")
			}
		}
		var err error
		s, err = c.Compile(schemaID)
		if err != nil {
			mu.Unlock()
			return nil, errors.New("schema compilation failed")
		}
		compiled[schemaID] = s
	}
	mu.Unlock()
	value, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil || s.Validate(value) != nil {
		return nil, errors.New("invalid document")
	}
	normalized, ok := normalize(value).(map[string]any)
	if !ok || normalized == nil {
		return nil, errors.New("invalid document")
	}
	return normalized, nil
}

// CompileStandaloneSchema compiles a schema from artifact bytes without loading
// external resources or sharing the published wire schema cache.
func CompileStandaloneSchema(data []byte) (*jsonschema.Schema, error) {
	if !strictJSON(data) || !BoundedNumbers(data) {
		return nil, errors.New("invalid schema document")
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	const uri = "urn:thinkpixel:xp:offline:evaluator-configuration"
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(offlineLoader{})
	if err := c.AddResource(uri, doc); err != nil {
		return nil, err
	}
	return c.Compile(uri)
}

// BoundedNumbers bounds numeric expansion before schema validation and exact rational comparison.
// This is a transport resource limit, not a revision of the semantic JSON schema.
func BoundedNumbers(body []byte) bool {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	for {
		token, err := d.Token()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
		if n, ok := token.(json.Number); ok {
			if len(n) > 4096 {
				return false
			}
			if i := strings.IndexAny(string(n), "eE"); i >= 0 {
				exponent, err := strconv.ParseInt(string(n)[i+1:], 10, 32)
				if err != nil || exponent < -4096 || exponent > 4096 {
					return false
				}
			}
		}
	}
}
