package delegation

import (
	"testing"
	"time"

	"github.com/kandev/kandev/internal/clarification/protocol"
)

func TestCreateGrantInputValidate(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	base := CreateGrantInput{
		DelegatorUserID: "user-1", DelegatorKind: DelegatorKindUser,
		WorkspaceID: "ws-1", DelegateProfileID: "prof-1",
		Subjects:  []string{protocol.ApprovalSubjectTaskPlan},
		Mode:      ModeActive,
		ExpiresAt: now.Add(24 * time.Hour),
		Now:       now,
	}
	grant, err := base.Validate()
	if err != nil {
		t.Fatalf("valid grant: %v", err)
	}
	if grant.Policy.RequireReasonMinChars != DefaultRequireReasonMinChars ||
		grant.Policy.MaxAppliedDecisions != DefaultMaxAppliedDecisions ||
		len(grant.Policy.AllowedDecisions) != 3 {
		t.Fatalf("policy was not normalized: %+v", grant.Policy)
	}
	if grant.PolicyVersion[:7] != "sha256:" {
		t.Fatalf("policy version = %q", grant.PolicyVersion)
	}
	if got := grant.Status(now); got != StatusActive {
		t.Fatalf("status = %q, want active", got)
	}

	cases := []struct {
		name  string
		apply func(*CreateGrantInput)
		code  string
	}{
		{"no delegator", func(in *CreateGrantInput) { in.DelegatorUserID = "" }, CodeGrantRequiresHuman},
		{"agent delegator", func(in *CreateGrantInput) { in.DelegatorKind = "agent" }, CodeGrantRequiresHuman},
		{"no workspace", func(in *CreateGrantInput) { in.WorkspaceID = "" }, CodeInvalidGrant},
		{"no profile", func(in *CreateGrantInput) { in.DelegateProfileID = "" }, CodeInvalidGrant},
		{"bad mode", func(in *CreateGrantInput) { in.Mode = "always" }, CodeInvalidGrant},
		{"empty subjects", func(in *CreateGrantInput) { in.Subjects = nil }, CodeInvalidGrant},
		{"unknown subject", func(in *CreateGrantInput) { in.Subjects = []string{"task_move"} }, CodeInvalidGrant},
		{"past expiry", func(in *CreateGrantInput) { in.ExpiresAt = now.Add(-time.Minute) }, CodeInvalidGrant},
		{"over max window", func(in *CreateGrantInput) { in.ExpiresAt = now.Add(MaximumGrantWindow + time.Hour) }, CodeInvalidGrant},
		{"reason policy too high", func(in *CreateGrantInput) {
			in.Policy.RequireReasonMinChars = MaximumPolicyReasonMinChars + 1
		}, CodeInvalidGrant},
		{"decision limit too high", func(in *CreateGrantInput) {
			in.Policy.MaxAppliedDecisions = MaxAppliedDecisionsCeiling + 1
		}, CodeInvalidGrant},
		{"unknown decision", func(in *CreateGrantInput) {
			in.Policy.AllowedDecisions = []string{"auto"}
		}, CodeInvalidGrant},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := base
			tc.apply(&input)
			_, err := input.Validate()
			refusal, ok := AsRefusal(err)
			if !ok || refusal.Code != tc.code {
				t.Fatalf("err = %v, want %s", err, tc.code)
			}
		})
	}
}

func TestValidateReason(t *testing.T) {
	policy := Policy{RequireReasonMinChars: 10, AllowedDecisions: []string{DecisionApprove, DecisionRevise}}
	if err := ValidateReason(policy, DecisionApprove, "a sufficiently long reason"); err != nil {
		t.Fatalf("allowed reason: %v", err)
	}
	if err := ValidateReason(policy, DecisionApprove, "short"); !IsRefusal(err, CodePolicyRefused) {
		t.Fatalf("short reason = %v", err)
	}
	if err := ValidateReason(policy, DecisionReject, "a sufficiently long reason"); !IsRefusal(err, CodePolicyRefused) {
		t.Fatalf("disallowed decision = %v", err)
	}
}
