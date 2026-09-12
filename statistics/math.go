package statistics

import (
	"math"
	"math/big"
	"regexp"
	"strings"
	"time"

	"gonum.org/v1/gonum/stat/distuv"
	"thinkpixelxp/ledger"
)

// timestamp is used only after schema validation and preserves all fractional
// digits. Do not replace it with nanosecond-truncating time.Time comparisons.
var timestampPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt][0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?Z$`)

func timestamp(s string) *big.Rat {
	if len(s) > 4096 || !timestampPattern.MatchString(s) {
		return nil
	}
	whole, frac, _ := strings.Cut(strings.TrimSuffix(strings.ToUpper(s), "Z"), ".")
	t, err := time.Parse("2006-01-02T15:04:05", whole)
	if err != nil {
		return nil
	}
	r := new(big.Rat).SetInt64(t.Unix())
	if frac != "" {
		v, ok := new(big.Rat).SetString("0." + frac)
		if !ok {
			return nil
		}
		r.Add(r, v)
	}
	return r
}
func encoded(r *big.Rat) *ledger.Rational {
	if r == nil {
		return nil
	}
	return &ledger.Rational{Numerator: r.Num().String(), Denominator: r.Denom().String()}
}

const maxBits = 65536

func bounded(r *big.Rat) bool { return r.Num().BitLen() <= maxBits && r.Denom().BitLen() <= maxBits }
func rational(r *ledger.Rational) *big.Rat {
	if r == nil || len(r.Numerator) > 4096 || len(r.Denominator) > 4096 {
		return nil
	}
	n, ok := new(big.Int).SetString(r.Numerator, 10)
	if !ok {
		return nil
	}
	d, ok := new(big.Int).SetString(r.Denominator, 10)
	if !ok || d.Sign() <= 0 {
		return nil
	}
	return new(big.Rat).SetFrac(n, d)
}

type moments struct {
	n            int
	sum, squares *big.Rat
	bad          bool
}

func (m *moments) add(x *big.Rat) {
	if m.sum == nil {
		m.sum = new(big.Rat)
		m.squares = new(big.Rat)
	}
	if x == nil || !bounded(x) || m.bad {
		m.bad = true
		return
	}
	if m.sum.Denom().BitLen()+x.Denom().BitLen() > maxBits || m.squares.Denom().BitLen()+2*x.Denom().BitLen() > maxBits {
		m.bad = true
		return
	}
	m.n++
	m.sum.Add(m.sum, x)
	m.squares.Add(m.squares, new(big.Rat).Mul(x, x))
	m.bad = !bounded(m.sum) || !bounded(m.squares)
}
func (m moments) mean() *big.Rat {
	if m.bad || m.n == 0 {
		return nil
	}
	return new(big.Rat).Quo(m.sum, big.NewRat(int64(m.n), 1))
}
func (m moments) variance() *big.Rat {
	if m.bad || m.n < 2 {
		return nil
	}
	square := new(big.Rat).Mul(m.sum, m.sum)
	square.Quo(square, big.NewRat(int64(m.n), 1))
	return new(big.Rat).Quo(new(big.Rat).Sub(m.squares, square), big.NewRat(int64(m.n-1), 1))
}
func finite(r *big.Rat) (float64, bool) {
	if r == nil {
		return 0, false
	}
	v, _ := r.Float64()
	return v, !math.IsNaN(v) && !math.IsInf(v, 0) && (v != 0 || r.Sign() == 0)
}
func srm(counts [2]int, weights [2]int64, alpha float64) SRM {
	s := SRM{Method: "pearson_chi_square_df1", State: "insufficient_data", Alpha: alpha, Counts: counts}
	n := float64(counts[0] + counts[1])
	stat := 0.0
	for i := range counts {
		s.Expected[i] = n * float64(weights[i]) / 10000
		if s.Expected[i] > 0 {
			d := float64(counts[i]) - s.Expected[i]
			stat += d * d / s.Expected[i]
		}
	}
	if s.Expected[0] < 5 || s.Expected[1] < 5 {
		return s
	}
	p := math.Erfc(math.Sqrt(stat / 2))
	s.PValue = &p
	s.State = "pass"
	if p < alpha {
		s.State = "fail"
	}
	return s
}
func wilson(p float64, n int) (float64, float64) {
	const z = 1.959963984540054
	nf := float64(n)
	den := 1 + z*z/nf
	center := (p + z*z/(2*nf)) / den
	radius := z * math.Sqrt(p*(1-p)/nf+z*z/(4*nf*nf)) / den
	return math.Max(0, center-radius), math.Min(1, center+radius)
}
func estimate(kind string, a, b moments, minimum int) Estimate {
	e := Estimate{State: "insufficient_data", Population: "itt", Confidence: 0.95, Method: "newcombe_wilson_difference"}
	if kind == "continuous" {
		e.Method = "welch_t_difference"
	}
	if a.bad || b.bad {
		e.State = "numeric_unavailable"
		return e
	}
	am, bm := a.mean(), b.mean()
	if am == nil || bm == nil {
		return e
	}
	diff := new(big.Rat).Sub(bm, am)
	e.Difference = encoded(diff)
	if a.n < minimum || b.n < minimum || a.n < 2 || b.n < 2 {
		return e
	}
	d, ok := finite(diff)
	if !ok {
		e.State = "numeric_unavailable"
		return e
	}
	var lower, upper float64
	if kind == "binary" {
		pa, _ := am.Float64()
		pb, _ := bm.Float64()
		la, ua := wilson(pa, a.n)
		lb, ub := wilson(pb, b.n)
		lower = math.Max(-1, d-math.Hypot(pb-lb, ua-pa))
		upper = math.Min(1, d+math.Hypot(ub-pb, pa-la))
	} else {
		va, oka := finite(new(big.Rat).Quo(a.variance(), big.NewRat(int64(a.n), 1)))
		vb, okb := finite(new(big.Rat).Quo(b.variance(), big.NewRat(int64(b.n), 1)))
		if !oka || !okb || math.IsInf(va+vb, 0) {
			e.State = "numeric_unavailable"
			return e
		}
		if va+vb == 0 {
			e.State = "degenerate_variance"
			return e
		}
		wa, wb := va/(va+vb), vb/(va+vb)
		df := 1 / (wa*wa/float64(a.n-1) + wb*wb/float64(b.n-1))
		critical := distuv.StudentsT{Mu: 0, Sigma: 1, Nu: df}.Quantile(0.975)
		radius := critical * math.Sqrt(va+vb)
		lower = d - radius
		upper = d + radius
	}
	if math.IsNaN(lower) || math.IsNaN(upper) || math.IsInf(lower, 0) || math.IsInf(upper, 0) || lower >= upper {
		e.State = "numeric_unavailable"
		return e
	}
	e.State = "available"
	e.Lower = &lower
	e.Upper = &upper
	return e
}
