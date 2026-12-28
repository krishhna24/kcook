package bench

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"sort"
)

func PassAtK(n, c, k int) (float64, error) {
	if err := checkNCK(n, c, k); err != nil {
		return 0, err
	}
	if n-c < k {
		return 1, nil
	}
	prod := 1.0
	for i := n - c + 1; i <= n; i++ {
		prod *= 1 - float64(k)/float64(i)
	}
	return 1 - prod, nil
}

func PassHatK(n, c, k int) (float64, error) {
	if err := checkNCK(n, c, k); err != nil {
		return 0, err
	}
	if c < k {
		return 0, nil
	}
	prod := 1.0
	for i := range k {
		prod *= float64(c-i) / float64(n-i)
	}
	return prod, nil
}

func checkNCK(n, c, k int) error {
	switch {
	case n < 1:
		return fmt.Errorf("bench: need at least one attempt, got n=%d", n)
	case c < 0 || c > n:
		return fmt.Errorf("bench: successes c=%d outside [0, n=%d]", c, n)
	case k < 1 || k > n:
		return fmt.Errorf("bench: k=%d outside [1, n=%d]", k, n)
	}
	return nil
}

type Interval struct {
	Lo     float64 `json:"lo"`
	Hi     float64 `json:"hi"`
	Level  float64 `json:"level"`
	Method string  `json:"method"`
}

func (iv Interval) String() string { return fmt.Sprintf("[%.1f, %.1f]", 100*iv.Lo, 100*iv.Hi) }

func checkProportion(x, n int, level float64) error {
	if n < 1 {
		return fmt.Errorf("bench: interval needs n >= 1, got %d", n)
	}
	if x < 0 || x > n {
		return fmt.Errorf("bench: successes %d outside [0, %d]", x, n)
	}
	if !(level > 0 && level < 1) {
		return fmt.Errorf("bench: level %v outside (0, 1)", level)
	}
	return nil
}

func normalQuantile2(level float64) float64 { return math.Sqrt2 * math.Erfinv(level) }

func WilsonInterval(x, n int, level float64) (Interval, error) {
	if err := checkProportion(x, n, level); err != nil {
		return Interval{}, err
	}
	z := normalQuantile2(level)
	nf, p := float64(n), float64(x)/float64(n)
	z2 := z * z
	den := 1 + z2/nf
	center := (p + z2/(2*nf)) / den
	half := z / den * math.Sqrt(p*(1-p)/nf+z2/(4*nf*nf))
	lo, hi := math.Max(0, center-half), math.Min(1, center+half)
	if x == 0 {
		lo = 0
	}
	if x == n {
		hi = 1
	}
	return Interval{Lo: lo, Hi: hi, Level: level, Method: "wilson"}, nil
}

func JeffreysInterval(x, n int, level float64) (Interval, error) {
	if err := checkProportion(x, n, level); err != nil {
		return Interval{}, err
	}
	a, b := float64(x)+0.5, float64(n-x)+0.5
	tail := (1 - level) / 2
	iv := Interval{Lo: 0, Hi: 1, Level: level, Method: "jeffreys"}
	if x > 0 {
		iv.Lo = BetaQuantile(tail, a, b)
	}
	if x < n {
		iv.Hi = BetaQuantile(1-tail, a, b)
	}
	return iv, nil
}

func RegIncBeta(x, a, b float64) float64 {
	switch {
	case x <= 0:
		return 0
	case x >= 1:
		return 1
	}
	la, _ := math.Lgamma(a)
	lb, _ := math.Lgamma(b)
	lab, _ := math.Lgamma(a + b)
	front := math.Exp(lab - la - lb + a*math.Log(x) + b*math.Log1p(-x))
	if x < (a+1)/(a+b+2) {
		return front * betaCF(x, a, b) / a
	}
	return 1 - front*betaCF(1-x, b, a)/b
}

func betaCF(x, a, b float64) float64 {
	const (
		maxIter = 10000
		eps     = 1e-16
		tiny    = 1e-300
	)
	qab, qap, qam := a+b, a+1, a-1
	c, d := 1.0, 1-qab*x/qap
	if math.Abs(d) < tiny {
		d = tiny
	}
	d = 1 / d
	h := d
	for m := 1; m <= maxIter; m++ {
		mf := float64(m)
		m2 := 2 * mf
		aa := mf * (b - mf) * x / ((qam + m2) * (a + m2))
		d = 1 + aa*d
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = 1 + aa/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		h *= d * c
		aa = -(a + mf) * (qab + mf) * x / ((a + m2) * (qap + m2))
		d = 1 + aa*d
		if math.Abs(d) < tiny {
			d = tiny
		}
		c = 1 + aa/c
		if math.Abs(c) < tiny {
			c = tiny
		}
		d = 1 / d
		del := d * c
		h *= del
		if math.Abs(del-1) < eps {
			break
		}
	}
	return h
}

func BetaQuantile(p, a, b float64) float64 {
	if p <= 0 {
		return 0
	}
	if p >= 1 {
		return 1
	}
	lo, hi := 0.0, 1.0
	for i := 0; i < 200 && hi-lo > 1e-15; i++ {
		mid := (lo + hi) / 2
		if RegIncBeta(mid, a, b) < p {
			lo = mid
		} else {
			hi = mid
		}
	}
	return (lo + hi) / 2
}

type BootstrapOptions struct {
	Samples int     `json:"samples"`
	Seed    uint64  `json:"seed"`
	Level   float64 `json:"level"`
}

func (o BootstrapOptions) withDefaults() BootstrapOptions {
	if o.Samples == 0 {
		o.Samples = 10000
	}
	if o.Level == 0 {
		o.Level = 0.95
	}
	return o
}

func newRNG(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
}

func BootstrapTasks(nTasks int, stat func(idx []int) float64, o BootstrapOptions) (Interval, error) {
	o = o.withDefaults()
	if nTasks < 1 {
		return Interval{}, errors.New("bench: bootstrap needs at least one task")
	}
	if !(o.Level > 0 && o.Level < 1) || o.Samples < 1 {
		return Interval{}, fmt.Errorf("bench: bad bootstrap options %+v", o)
	}
	rng := newRNG(o.Seed)
	idx := make([]int, nTasks)
	vals := make([]float64, o.Samples)
	for s := range vals {
		for i := range idx {
			idx[i] = rng.IntN(nTasks)
		}
		vals[s] = stat(idx)
	}
	sort.Float64s(vals)
	tail := (1 - o.Level) / 2
	return Interval{Lo: quantile7(vals, tail), Hi: quantile7(vals, 1-tail), Level: o.Level, Method: "bootstrap-percentile"}, nil
}

func BootstrapMean(v []float64, o BootstrapOptions) (Interval, error) {
	return BootstrapTasks(len(v), func(idx []int) float64 {
		s := 0.0
		for _, i := range idx {
			s += v[i]
		}
		return s / float64(len(idx))
	}, o)
}

func quantile7(sorted []float64, q float64) float64 {
	n := len(sorted)
	if n == 1 {
		return sorted[0]
	}
	h := float64(n-1) * q
	lo := int(math.Floor(h))
	if lo >= n-1 {
		return sorted[n-1]
	}
	return sorted[lo] + (h-float64(lo))*(sorted[lo+1]-sorted[lo])
}

type McNemarResult struct {
	Both          int     `json:"both_pass"`
	BaselineOnly  int     `json:"baseline_only"`
	CandidateOnly int     `json:"candidate_only"`
	Neither       int     `json:"neither"`
	P             float64 `json:"p"`
}

func McNemarExact(baseline, candidate []bool) (McNemarResult, error) {
	if len(baseline) != len(candidate) {
		return McNemarResult{}, fmt.Errorf("bench: McNemar needs paired outcomes, got %d and %d", len(baseline), len(candidate))
	}
	var r McNemarResult
	for i := range baseline {
		switch {
		case baseline[i] && candidate[i]:
			r.Both++
		case baseline[i]:
			r.BaselineOnly++
		case candidate[i]:
			r.CandidateOnly++
		default:
			r.Neither++
		}
	}
	r.P = binomTwoSidedHalf(r.BaselineOnly, r.CandidateOnly)
	return r, nil
}

func binomTwoSidedHalf(b, c int) float64 {
	n := b + c
	if n == 0 {
		return 1
	}
	m := min(b, c)
	sum := new(big.Int)
	coef := big.NewInt(1)
	for i := 0; i <= m; i++ {
		sum.Add(sum, coef)
		coef.Mul(coef, big.NewInt(int64(n-i)))
		coef.Quo(coef, big.NewInt(int64(i+1)))
	}
	sum.Lsh(sum, 1)
	p, _ := new(big.Rat).SetFrac(sum, new(big.Int).Lsh(big.NewInt(1), uint(n))).Float64()
	return math.Min(1, p)
}

type PermutationOptions struct {
	MaxExact int    `json:"max_exact"`
	Samples  int    `json:"samples"`
	Seed     uint64 `json:"seed"`
}

type PermutationResult struct {
	MeanDiff float64 `json:"mean_diff"`
	P        float64 `json:"p"`
	Exact    bool    `json:"exact"`
	NonZero  int     `json:"nonzero"`
	Draws    int     `json:"draws"`
}

func PairedPermutationTest(baseline, candidate []float64, o PermutationOptions) (PermutationResult, error) {
	if len(baseline) != len(candidate) {
		return PermutationResult{}, fmt.Errorf("bench: permutation test needs paired values, got %d and %d", len(baseline), len(candidate))
	}
	if len(baseline) == 0 {
		return PermutationResult{}, errors.New("bench: permutation test needs at least one pair")
	}
	if o.MaxExact == 0 {
		o.MaxExact = 20
	}
	if o.Samples == 0 {
		o.Samples = 100000
	}
	var d []float64
	total := 0.0
	for i := range baseline {
		x := candidate[i] - baseline[i]
		total += x
		if x != 0 {
			d = append(d, x)
		}
	}
	res := PermutationResult{MeanDiff: total / float64(len(baseline)), NonZero: len(d)}
	if len(d) == 0 {
		res.P, res.Exact, res.Draws = 1, true, 1
		return res, nil
	}
	obs := math.Abs(total)
	tol := 1e-9 * (1 + obs)
	hit := func(s float64) bool { return math.Abs(s) >= obs-tol }
	if len(d) <= o.MaxExact {
		m := len(d)
		hits := 0
		for mask := range 1 << m {
			s := 0.0
			for j, x := range d {
				if mask&(1<<j) != 0 {
					s -= x
				} else {
					s += x
				}
			}
			if hit(s) {
				hits++
			}
		}
		res.Exact, res.Draws = true, 1<<m
		res.P = float64(hits) / float64(res.Draws)
		return res, nil
	}
	rng := newRNG(o.Seed)
	hits := 0
	for range o.Samples {
		s := 0.0
		for _, x := range d {
			if rng.Uint64()&1 == 1 {
				s -= x
			} else {
				s += x
			}
		}
		if hit(s) {
			hits++
		}
	}
	res.Draws = o.Samples
	res.P = float64(hits+1) / float64(o.Samples+1)
	return res, nil
}

func HolmBonferroni(p []float64) []float64 {
	m := len(p)
	order := make([]int, m)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return p[order[a]] < p[order[b]] })
	adj := make([]float64, m)
	running := 0.0
	for rank, i := range order {
		v := math.Min(1, float64(m-rank)*p[i])
		running = math.Max(running, v)
		adj[i] = running
	}
	return adj
}

const (
	OutcomeMajority TaskOutcome = "majority"
	OutcomeAny      TaskOutcome = "any"
	OutcomeAll      TaskOutcome = "all"
)
