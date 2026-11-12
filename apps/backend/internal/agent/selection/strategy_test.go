package selection

import (
	"reflect"
	"testing"
)

func TestResolveStrategyOrdersAndRotatesConfiguredCandidates(t *testing.T) {
	candidates := []StrategyCandidate{{ProfileID: "c", Position: 2}, {ProfileID: "a", Position: 0}, {ProfileID: "b", Position: 1}}
	ordered := ResolveStrategy(StrategyInput{Strategy: StrategyOrdered, Candidates: candidates})
	if got := rankedIDs(ordered); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("ordered = %v", got)
	}
	roundRobin := ResolveStrategy(StrategyInput{Strategy: StrategyRoundRobin, Candidates: candidates, State: StrategyState{LastCandidateID: "b", LastCandidatePos: 1}})
	if got := rankedIDs(roundRobin); !reflect.DeepEqual(got, []string{"c", "a", "b"}) {
		t.Fatalf("round robin = %v", got)
	}
	removed := ResolveStrategy(StrategyInput{Strategy: StrategyRoundRobin, Candidates: []StrategyCandidate{{ProfileID: "a", Position: 0}, {ProfileID: "c", Position: 1}}, State: StrategyState{LastCandidateID: "b", LastCandidatePos: 1}})
	if got := rankedIDs(removed); !reflect.DeepEqual(got, []string{"c", "a"}) {
		t.Fatalf("removed cursor fallback = %v", got)
	}
}

func TestResolveWeightedStrategyUsesDecayedWeightsWithoutReplacement(t *testing.T) {
	candidates := []StrategyCandidate{
		{ProfileID: "a", Position: 0, BaseWeight: 1},
		{ProfileID: "b", Position: 1, BaseWeight: 1},
	}
	ordered := ResolveStrategy(StrategyInput{Strategy: StrategyWeighted, Candidates: candidates, State: StrategyState{UsageCounts: map[string]int64{"a": 20}}, Rand: func() float64 { return 0.5 }})
	if got := rankedIDs(ordered); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("decayed selection = %v", got)
	}
	if got := weightedIndex([]float64{0, 0}, 0, func() float64 { return 0.9 }); got != 0 {
		t.Fatalf("all-zero weighted fallback index = %d, want first configured candidate", got)
	}
}

func TestResolveLegacyStrategyMatchesRanker(t *testing.T) {
	candidate := StrategyCandidate{ProfileID: "a", Position: 0, Tags: []string{"preferred"}, QuotaState: QuotaKnown, Remaining: 20}
	got := ResolveStrategy(StrategyInput{Candidates: []StrategyCandidate{candidate}, Preferences: RankPreferences{PreferredTags: []string{"preferred"}}})
	if len(got) != 1 || got[0].Reason != ReasonPreferredTagMatch {
		t.Fatalf("legacy resolution = %#v", got)
	}
}

func rankedIDs(candidates []RankedCandidate) []string {
	ids := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.ProfileID)
	}
	return ids
}
