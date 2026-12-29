package contracts

import (
	"encoding/json"
	"math/big"
)

// EqualValue compares decoded JSON values without rounding numbers through float64.
func EqualValue(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			other, ok := y[k]
			if !ok || !EqualValue(v, other) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i, v := range x {
			if !EqualValue(v, y[i]) {
				return false
			}
		}
		return true
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		r, ok := new(big.Rat).SetString(string(x))
		if !ok {
			return false
		}
		s, ok := new(big.Rat).SetString(string(y))
		return ok && r.Cmp(s) == 0
	case string:
		y, ok := b.(string)
		return ok && x == y
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	default:
		return a == nil && b == nil
	}
}
