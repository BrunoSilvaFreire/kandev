package dynamic

import (
	"context"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestSelectContextUsesCandidateScheduleReason(t *testing.T) {
	engine := NewEngine()
	profile := Profile{ID: "dyn", Version: 1, Candidates: []Candidate{
		{ID: "preferred", Enabled: true, Reason: "preferred_tag_match"},
	}}
	decision, err := engine.SelectContext(context.Background(), "s1", profile, 0, "")
	if err != nil {
		t.Fatalf("SelectContext: %v", err)
	}
	if decision.Reason != "preferred_tag_match" {
		t.Fatalf("reason = %q, want preferred_tag_match", decision.Reason)
	}
}

func TestSelectLogsBoundedSelectionProvenanceAfterDecision(t *testing.T) {
	core, observed := observer.New(zapcore.InfoLevel)
	engine := NewEngine(WithDecisionLogger(zap.New(core)))
	profile := Profile{
		ID: "logical-profile", SelectionProfileID: "source-profile",
		Strategy: "ordered", Version: 2,
		Candidates: []Candidate{{ID: "concrete-profile", Enabled: true, Position: 0}},
	}
	decision, err := engine.SelectContext(context.Background(), "session-secret", profile, 0, "")
	if err != nil {
		t.Fatalf("SelectContext: %v", err)
	}
	if decision.SelectionStrategy != "ordered" || decision.SelectionProfileID != "source-profile" || decision.CandidateCount != 1 {
		t.Fatalf("decision provenance = %#v", decision)
	}
	entries := observed.All()
	if len(entries) != 1 || entries[0].Message != "dynamic route selected" {
		t.Fatalf("decision logs = %#v", entries)
	}
	fields := entries[0].ContextMap()
	for key, want := range map[string]string{
		"logical_profile_id":   "logical-profile",
		"execution_profile_id": "concrete-profile",
		"selection_profile_id": "source-profile",
		"selection_strategy":   "ordered",
		"selection_reason":     "ordered_priority",
	} {
		if got, ok := fields[key]; !ok || got != want {
			t.Errorf("log %s = %v, want %q", key, got, want)
		}
	}
	if _, ok := fields["session_id"]; ok {
		t.Fatal("decision log exposed session identity")
	}
	if _, ok := fields["provider_error"]; ok {
		t.Fatal("decision log exposed provider error")
	}
}

func TestSelectContextExplicitReasonWinsOverCandidateReason(t *testing.T) {
	engine := NewEngine()
	profile := Profile{ID: "dyn", Version: 1, Candidates: []Candidate{
		{ID: "candidate", Enabled: true, Reason: "preferred_tag_match"},
	}}
	decision, err := engine.SelectContextWithReason(context.Background(), "s2", profile, 0, "", "manual_skip")
	if err != nil {
		t.Fatalf("SelectContextWithReason: %v", err)
	}
	if decision.Reason != "manual_skip" {
		t.Fatalf("reason = %q, want manual_skip", decision.Reason)
	}
}

func TestSelectContextDefaultsToCandidateOrderWithoutReason(t *testing.T) {
	engine := NewEngine()
	profile := Profile{ID: "dyn", Version: 1, Candidates: []Candidate{{ID: "candidate", Enabled: true}}}
	decision, err := engine.SelectContext(context.Background(), "s3", profile, 0, "")
	if err != nil {
		t.Fatalf("SelectContext: %v", err)
	}
	if decision.Reason != "candidate_order" {
		t.Fatalf("reason = %q, want candidate_order", decision.Reason)
	}
}
