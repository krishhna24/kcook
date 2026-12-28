package bench

import (
	"math"
	"testing"
)

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if math.Abs(got-want) > tol {
		t.Errorf("%s = %.12g, want %.12g (±%g)", what, got, want, tol)
	}
}

func TestPassAtK(t *testing.T) {
	for _, tc := range []struct {
		n, c, k  int
		at, hat  float64
		hatExact bool
	}{
		{10, 3, 1, 0.3, 0.3, true},
		{10, 3, 5, 1 - 21.0/252, 0, true},
		{5, 2, 2, 0.7, 0.1, true},
		{200, 10, 100, 0.999228973937282, 0, true},
		{5, 4, 5, 1, 0, true},
		{5, 5, 5, 1, 1, true},
		{5, 0, 1, 0, 0, true},
		{3, 2, 2, 1, 1.0 / 3, true},
	} {
		at, err := PassAtK(tc.n, tc.c, tc.k)
		if err != nil {
			t.Fatal(err)
		}
		near(t, "pass@k", at, tc.at, 1e-12)
		hat, err := PassHatK(tc.n, tc.c, tc.k)
		if err != nil {
			t.Fatal(err)
		}
		near(t, "pass^k", hat, tc.hat, 1e-12)
	}
	for n := 1; n <= 8; n++ {
		for c := 0; c <= n; c++ {
			p1, _ := PassAtK(n, c, 1)
			near(t, "pass@1", p1, float64(c)/float64(n), 1e-12)
			for k := 1; k <= n; k++ {
				a, _ := PassAtK(n, c, k)
				h, _ := PassHatK(n, c, k)
				if h > a+1e-12 {
					t.Errorf("n=%d c=%d k=%d: pass^k %v > pass@k %v", n, c, k, h, a)
				}
			}
		}
	}
	for _, bad := range [][3]int{{0, 0, 1}, {5, 6, 1}, {5, -1, 1}, {5, 2, 0}, {5, 2, 6}} {
		if _, err := PassAtK(bad[0], bad[1], bad[2]); err == nil {
			t.Errorf("PassAtK%v: want error", bad)
		}
		if _, err := PassHatK(bad[0], bad[1], bad[2]); err == nil {
			t.Errorf("PassHatK%v: want error", bad)
		}
	}
}

func TestWilson(t *testing.T) {
	for _, tc := range []struct {
		x, n   int
		lo, hi float64
	}{
		{81, 263, 0.2552885199, 0.3662095770},
		{0, 10, 0, 0.2775327999},
		{2, 10, 0.0566821515, 0.5098375285},
		{5, 10, 0.2365930905, 0.7634069095},
		{8, 40, 0.1049998973, 0.3475730635},
		{20, 40, 0.3519952693, 0.6480047307},
		{10, 10, 1 - 0.2775327999, 1},
	} {
		iv, err := WilsonInterval(tc.x, tc.n, 0.95)
		if err != nil {
			t.Fatal(err)
		}
		near(t, "wilson lo", iv.Lo, tc.lo, 1e-9)
		near(t, "wilson hi", iv.Hi, tc.hi, 1e-9)
	}
	iv, _ := WilsonInterval(20, 40, 0.95)
	near(t, "half width at n=40", (iv.Hi-iv.Lo)/2, 0.148, 0.002)
}

func TestBetaFunctions(t *testing.T) {
	for _, x := range []float64{0.01, 0.3, 0.5, 0.9} {
		near(t, "I_x(2.5,1)", RegIncBeta(x, 2.5, 1), math.Pow(x, 2.5), 1e-13)
		near(t, "I_x(1,3)", RegIncBeta(x, 1, 3), 1-(1-x)*(1-x)*(1-x), 1e-13)
		near(t, "symmetry", RegIncBeta(x, 2.5, 8.5), 1-RegIncBeta(1-x, 8.5, 2.5), 1e-13)
	}
	near(t, "I_0.3(2.5,8.5)", RegIncBeta(0.3, 2.5, 8.5), 0.7450084485, 1e-8)
	near(t, "quantile Beta(1,1)", BetaQuantile(0.37, 1, 1), 0.37, 1e-13)
	near(t, "quantile Beta(3,1)", BetaQuantile(0.2, 3, 1), math.Cbrt(0.2), 1e-13)
	for _, p := range []float64{1e-6, 0.025, 0.5, 0.975} {
		q := BetaQuantile(p, 4.5, 30.5)
		near(t, "round trip", RegIncBeta(q, 4.5, 30.5), p, 1e-12)
	}
}

func TestJeffreysAndClopperPearson(t *testing.T) {
	for _, tc := range []struct {
		x, n   int
		lo, hi float64
	}{
		{2, 10, 0.04405941, 0.50277450},
		{8, 40, 0.09937401, 0.34222112},
		{20, 40, 0.34960350, 0.65039650},
	} {
		iv, err := JeffreysInterval(tc.x, tc.n, 0.95)
		if err != nil {
			t.Fatal(err)
		}
		near(t, "jeffreys lo", iv.Lo, tc.lo, 2e-6)
		near(t, "jeffreys hi", iv.Hi, tc.hi, 2e-6)
	}
	iv, _ := JeffreysInterval(0, 5, 0.95)
	if iv.Lo != 0 || !(iv.Hi > 0 && iv.Hi < 1) {
		t.Errorf("jeffreys 0/5 = %+v, want lo 0", iv)
	}
	iv, _ = JeffreysInterval(5, 5, 0.95)
	if iv.Hi != 1 {
		t.Errorf("jeffreys 5/5 = %+v, want hi 1", iv)
	}

	cp, _ := clopperPearson(2, 10)
	near(t, "cp lo", cp.Lo, 0.02521073, 2e-6)
	near(t, "cp hi", cp.Hi, 0.55609546, 2e-6)
	cp, _ = clopperPearson(0, 7)
	near(t, "cp 0/7 hi", cp.Hi, 1-math.Pow(0.025, 1.0/7), 1e-12)
	cp, _ = clopperPearson(7, 7)
	near(t, "cp 7/7 lo", cp.Lo, math.Pow(0.025, 1.0/7), 1e-12)

	for n := 1; n <= 30; n++ {
		for x := 0; x <= n; x++ {
			j, _ := JeffreysInterval(x, n, 0.95)
			c, _ := clopperPearson(x, n)
			if j.Lo < c.Lo-1e-12 || j.Hi > c.Hi+1e-12 {
				t.Fatalf("%d/%d: jeffreys %v not inside clopper-pearson %v", x, n, j, c)
			}
		}
	}
	for _, bad := range [][2]int{{0, 0}, {-1, 3}, {4, 3}} {
		if _, err := JeffreysInterval(bad[0], bad[1], 0.95); err == nil {
			t.Errorf("Jeffreys%v: want error", bad)
		}
		if _, err := WilsonInterval(bad[0], bad[1], 0.95); err == nil {
			t.Errorf("Wilson%v: want error", bad)
		}
	}
	if _, err := WilsonInterval(1, 2, 1); err == nil {
		t.Error("level 1: want error")
	}
}

func TestMcNemarExact(t *testing.T) {
	mk := func(both, bOnly, cOnly, neither int) ([]bool, []bool) {
		var a, b []bool
		add := func(n int, x, y bool) {
			for range n {
				a, b = append(a, x), append(b, y)
			}
		}
		add(both, true, true)
		add(bOnly, true, false)
		add(cOnly, false, true)
		add(neither, false, false)
		return a, b
	}
	for _, tc := range []struct {
		b, c int
		p    float64
	}{
		{1, 7, 18.0 / 256},
		{3, 3, 1},
		{0, 10, 2.0 / 1024},
		{10, 25, 0.016673847800121},
		{2, 0, 0.5},
		{0, 0, 1},
	} {
		base, cand := mk(4, tc.b, tc.c, 5)
		r, err := McNemarExact(base, cand)
		if err != nil {
			t.Fatal(err)
		}
		if r.Both != 4 || r.Neither != 5 || r.BaselineOnly != tc.b || r.CandidateOnly != tc.c {
			t.Errorf("counts = %+v", r)
		}
		near(t, "mcnemar p", r.P, tc.p, 1e-14)
	}
	if _, err := McNemarExact([]bool{true}, nil); err == nil {
		t.Error("unpaired: want error")
	}
}

func TestPairedPermutation(t *testing.T) {
	r, err := PairedPermutationTest(make([]float64, 5), []float64{1, 1, 1, 1, 1}, PermutationOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Exact || r.Draws != 32 || r.NonZero != 5 {
		t.Errorf("result = %+v", r)
	}
	near(t, "p", r.P, 2.0/32, 1e-15)
	near(t, "mean diff", r.MeanDiff, 1, 1e-15)

	base := []float64{0, 0.2, 0.4, 0.2, 0, 0, 0.6, 0.5}
	d := []float64{0.2, 0.4, -0.2, 0.6, 0.8, 0.2, -0.4, 0}
	cand := make([]float64, len(base))
	for i := range base {
		cand[i] = base[i] + d[i]
	}
	r, _ = PairedPermutationTest(base, cand, PermutationOptions{})
	if r.NonZero != 7 || r.Draws != 128 {
		t.Errorf("result = %+v", r)
	}
	near(t, "p", r.P, 34.0/128, 1e-15)

	mc, _ := PairedPermutationTest(base, cand, PermutationOptions{MaxExact: 1, Samples: 200000, Seed: 7})
	if mc.Exact {
		t.Error("want Monte Carlo")
	}
	near(t, "mc p", mc.P, 34.0/128, 0.005)
	mc2, _ := PairedPermutationTest(base, cand, PermutationOptions{MaxExact: 1, Samples: 200000, Seed: 7})
	if mc != mc2 {
		t.Errorf("same seed, different result: %+v vs %+v", mc, mc2)
	}

	r, _ = PairedPermutationTest([]float64{0.5, 1}, []float64{0.5, 1}, PermutationOptions{})
	if r.P != 1 {
		t.Errorf("identical inputs: p = %v", r.P)
	}
}

func TestHolmBonferroni(t *testing.T) {
	got := HolmBonferroni([]float64{0.01, 0.04, 0.03, 0.005})
	want := []float64{0.03, 0.06, 0.06, 0.02}
	for i := range want {
		near(t, "holm", got[i], want[i], 1e-15)
	}
	got = HolmBonferroni([]float64{0.6, 0.9})
	near(t, "cap", got[0], 1, 0)
	near(t, "cap", got[1], 1, 0)
	if len(HolmBonferroni(nil)) != 0 {
		t.Error("empty family")
	}
}

func TestBootstrap(t *testing.T) {
	v := []float64{1, 0, 1, 1, 0, 0.6, 0.2, 1, 0, 0.8}
	o := BootstrapOptions{Samples: 4000, Seed: 42}
	a, err := BootstrapMean(v, o)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := BootstrapMean(v, o)
	if a != b {
		t.Errorf("same seed, different interval: %v vs %v", a, b)
	}
	c, _ := BootstrapMean(v, BootstrapOptions{Samples: 4000, Seed: 43})
	if a == c {
		t.Error("different seeds gave the identical interval")
	}
	m := mean(v)
	if !(a.Lo < m && m < a.Hi) || a.Lo < 0 || a.Hi > 1 || a.Level != 0.95 {
		t.Errorf("interval %+v around mean %v", a, m)
	}
	sd := 0.0
	for _, x := range v {
		sd += (x - m) * (x - m)
	}
	sd = math.Sqrt(sd / float64(len(v)))
	near(t, "width", a.Hi-a.Lo, 2*1.96*sd/math.Sqrt(float64(len(v))), 0.06)

	k, _ := BootstrapMean([]float64{0.4, 0.4, 0.4}, o)
	near(t, "constant lo", k.Lo, 0.4, 1e-15)
	near(t, "constant hi", k.Hi, 0.4, 1e-15)
	if _, err := BootstrapMean(nil, o); err == nil {
		t.Error("empty: want error")
	}
	near(t, "q7", quantile7([]float64{1, 2, 3, 4}, 0.25), 1.75, 1e-15)
}

func clopperPearson(x, n int) (Interval, error) {
	const level = 0.95
	if err := checkProportion(x, n, level); err != nil {
		return Interval{}, err
	}
	tail := (1 - level) / 2
	iv := Interval{Lo: 0, Hi: 1, Level: level, Method: "clopper-pearson"}
	if x > 0 {
		iv.Lo = BetaQuantile(tail, float64(x), float64(n-x+1))
	}
	if x < n {
		iv.Hi = BetaQuantile(1-tail, float64(x+1), float64(n-x))
	}
	return iv, nil
}
