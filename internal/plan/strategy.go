package plan

import "fmt"

type StrategyID string

const (
	ReuseSibling     StrategyID = "reuse-sibling"
	NewHelperScratch StrategyID = "newhelper-scratch"
	ReuseScratch     StrategyID = "reuse-scratch"
	NewHelperSibling StrategyID = "newhelper-sibling"
)

type Strategy struct {
	ID       StrategyID
	Helpers  string
	Template string
}

var AllStrategies = []Strategy{
	{ReuseSibling, "reuse", "sibling"},
	{NewHelperScratch, "new", "scratch"},
	{ReuseScratch, "reuse", "scratch"},
	{NewHelperSibling, "new", "sibling"},
}

var strategyByID = func() map[StrategyID]Strategy {
	m := map[StrategyID]Strategy{}
	for _, s := range AllStrategies {
		m[s.ID] = s
	}
	return m
}()

func pickStrategies(n int, ids []StrategyID) ([]Strategy, error) {
	if len(ids) > 0 {
		out := make([]Strategy, 0, len(ids))
		seen := map[StrategyID]bool{}
		for _, id := range ids {
			s, ok := strategyByID[id]
			if !ok {
				return nil, fmt.Errorf("plan: unknown strategy %q", id)
			}
			if seen[id] {
				return nil, fmt.Errorf("plan: strategy %q listed twice (plans must differ by strategy)", id)
			}
			seen[id] = true
			out = append(out, s)
		}
		return out, nil
	}
	if n <= 0 {
		n = DefaultN
	}
	if n > len(AllStrategies) {
		return nil, fmt.Errorf("plan: N = %d, but there are only %d distinct strategies", n, len(AllStrategies))
	}
	return AllStrategies[:n], nil
}
