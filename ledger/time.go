package ledger

import (
	"math/big"
	"strings"
	"time"
)

// epoch parses already schema-validated UTC timestamps without losing fractional
// digits or overflowing time.Duration on long measurement windows.
func epoch(value string) *big.Rat {
	value = strings.TrimSuffix(strings.ToUpper(value), "Z")
	whole, fraction, _ := strings.Cut(value, ".")
	t, err := time.Parse("2006-01-02T15:04:05", whole)
	if err != nil {
		return nil
	}
	r := new(big.Rat).SetInt64(t.Unix())
	if fraction != "" {
		f, ok := new(big.Rat).SetString("0." + fraction)
		if !ok {
			return nil
		}
		r.Add(r, f)
	}
	return r
}
