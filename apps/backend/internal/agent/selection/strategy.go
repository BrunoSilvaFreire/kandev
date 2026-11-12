package selection

import (
	"math"
	"sort"
)

type SelectionStrategy string

const (
	StrategyLegacyRanked SelectionStrategy = "legacy_ranked"
	StrategyOrdered      SelectionStrategy = "ordered"
	StrategyRoundRobin   SelectionStrategy = "round_robin"
	StrategyWeighted     SelectionStrategy = "weighted"

	ReasonOrderedPriority = "ordered_priority"
	ReasonRoundRobin      = "round_robin_rotation"
	ReasonWeighted        = "weighted_selection"
)

type StrategyState struct {
	Revision         int64
	LastCandidateID  string
	LastCandidatePos int
	UsageCounts      map[string]int64
}

type StrategyCandidate struct {
	ProfileID  string
	Position   int
	BaseWeight int
	Tags       []string
	QuotaState QuotaState
	Remaining  float64
}

type StrategyInput struct {
	Strategy             SelectionStrategy
	Candidates           []StrategyCandidate
	Preferences          RankPreferences
	PreferredUnavailable bool
	State                StrategyState
	Rand                 func() float64
}

func ResolveStrategy(input StrategyInput) []RankedCandidate {
	if input.Strategy == "" || input.Strategy == StrategyLegacyRanked {
		legacy := make([]RankCandidate, 0, len(input.Candidates))
		for _, candidate := range input.Candidates {
			legacy = append(legacy, RankCandidate{ProfileID: candidate.ProfileID, Position: candidate.Position, Tags: candidate.Tags, QuotaState: candidate.QuotaState, Remaining: candidate.Remaining})
		}
		return RankCandidates(RankInput{Candidates: legacy, Preferences: input.Preferences, PreferredUnavailable: input.PreferredUnavailable, Rand: input.Rand})
	}
	candidates := append([]StrategyCandidate(nil), input.Candidates...)
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Position < candidates[j].Position })
	switch input.Strategy {
	case StrategyOrdered:
		return strategyResults(candidates, ReasonOrderedPriority)
	case StrategyRoundRobin:
		if len(candidates) == 0 {
			return nil
		}
		start := 0
		if input.State.LastCandidateID != "" {
			found := false
			for i := range candidates {
				if candidates[i].ProfileID == input.State.LastCandidateID {
					start = (i + 1) % len(candidates)
					found = true
					break
				}
			}
			if !found {
				start = input.State.LastCandidatePos
				if start < 0 {
					start = 0
				}
				if start >= len(candidates) {
					start = 0
				}
			}
		}
		rotated := append(append([]StrategyCandidate(nil), candidates[start:]...), candidates[:start]...)
		return strategyResults(rotated, ReasonRoundRobin)
	case StrategyWeighted:
		return weightedStrategy(candidates, input.State.UsageCounts, input.Rand)
	default:
		return nil
	}
}

func strategyResults(candidates []StrategyCandidate, reason string) []RankedCandidate {
	result := make([]RankedCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		result = append(result, RankedCandidate{ProfileID: candidate.ProfileID, Reason: reason})
	}
	return result
}

func weightedStrategy(candidates []StrategyCandidate, usage map[string]int64, randFn func() float64) []RankedCandidate {
	remaining := append([]StrategyCandidate(nil), candidates...)
	result := make([]RankedCandidate, 0, len(remaining))
	for len(remaining) > 0 {
		weights := make([]float64, len(remaining))
		total := 0.0
		for i, candidate := range remaining {
			base := candidate.BaseWeight
			if base < 1 {
				base = 1
			}
			weights[i] = float64(base) / (1 + float64(usage[candidate.ProfileID]))
			total += weights[i]
		}
		selected := weightedIndex(weights, total, randFn)
		result = append(result, RankedCandidate{ProfileID: remaining[selected].ProfileID, Reason: ReasonWeighted})
		remaining = append(remaining[:selected], remaining[selected+1:]...)
	}
	return result
}

func weightedIndex(weights []float64, total float64, randFn func() float64) int {
	if total <= 0 || math.IsInf(total, 0) || math.IsNaN(total) || randFn == nil {
		return 0
	}
	draw := randFn()
	if math.IsNaN(draw) || draw < 0 {
		draw = 0
	}
	if draw >= 1 {
		draw = math.Nextafter(1, 0)
	}
	threshold := draw * total
	for i, weight := range weights {
		if threshold < weight {
			return i
		}
		threshold -= weight
	}
	return 0
}
