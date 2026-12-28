package synth

import (
	"hash/fnv"
	"math"
	"math/rand/v2"
)

const DefaultK = 2

type ModePolicy struct {
	K     int
	Alpha float64
	Seed  uint64
}

func (p ModePolicy) Mode(unit string, n int, haveTemplate bool) (Mode, string) {
	k := p.K
	if k <= 0 {
		k = DefaultK
	}
	switch {
	case !haveTemplate:
		return ModeFree, "no template mined for this unit"
	case n >= k:
		return ModeFree, "hard switch: unit failed at least K times"
	case p.Alpha > 0 && p.Alpha < 1 && n > 0:
		if p.draw(unit, n) >= math.Pow(p.Alpha, float64(n)) {
			return ModeFree, "seeded decay draw fell above alpha^n"
		}
	}
	return ModeTemplate, "template available and under the failure threshold"
}

func (p ModePolicy) draw(unit string, n int) float64 {
	h := fnv.New64a()
	h.Write([]byte(unit))
	r := rand.New(rand.NewPCG(p.Seed, h.Sum64()^uint64(n)*0x9e3779b97f4a7c15))
	return r.Float64()
}
