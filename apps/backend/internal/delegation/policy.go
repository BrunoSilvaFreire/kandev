package delegation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kandev/kandev/internal/clarification/protocol"
)

// CreateGrantInput is the validated, caller-independent input to grant
// creation. The delegator fields are filled from the authenticated caller,
// never from a payload.
type CreateGrantInput struct {
	DelegatorUserID   string
	DelegatorKind     string
	WorkspaceID       string
	DelegateProfileID string
	DelegateTaskID    string
	Subjects          []string
	Mode              string
	Policy            Policy
	ExpiresAt         time.Time
	Now               time.Time
}

// NormalizeSubjects validates the allowlist and returns a sorted copy so the
// policy digest is stable regardless of the caller's ordering.
func NormalizeSubjects(subjects []string) ([]string, error) {
	if len(subjects) == 0 {
		return nil, NewRefusal(CodeInvalidGrant,
			"subjects must be a non-empty subset of %s", strings.Join(protocol.DelegableApprovalSubjects, ", "))
	}
	seen := make(map[string]struct{}, len(subjects))
	out := make([]string, 0, len(subjects))
	for _, subject := range subjects {
		trimmed := strings.TrimSpace(subject)
		if !protocol.IsDelegableApprovalSubject(trimmed) {
			return nil, NewRefusal(CodeInvalidGrant,
				"subjects must be a non-empty subset of %s", strings.Join(protocol.DelegableApprovalSubjects, ", "))
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return out, nil
}

// NormalizePolicy fills defaults and validates bounds. An empty
// AllowedDecisions means all three decisions are allowed.
func NormalizePolicy(policy Policy) (Policy, error) {
	if policy.RequireReasonMinChars < 0 || policy.RequireReasonMinChars > MaximumPolicyReasonMinChars {
		return Policy{}, NewRefusal(CodeInvalidGrant,
			"policy.require_reason_min_chars must be between 0 and %d", MaximumPolicyReasonMinChars)
	}
	if policy.RequireReasonMinChars == 0 {
		policy.RequireReasonMinChars = DefaultRequireReasonMinChars
	}
	if policy.MaxAppliedDecisions < 0 || policy.MaxAppliedDecisions > MaxAppliedDecisionsCeiling {
		return Policy{}, NewRefusal(CodeInvalidGrant,
			"policy.max_applied_decisions must be between 0 and %d", MaxAppliedDecisionsCeiling)
	}
	if policy.MaxAppliedDecisions == 0 {
		policy.MaxAppliedDecisions = DefaultMaxAppliedDecisions
	}
	if policy.MaxAppliedDecisionsPerDay < 0 || policy.MaxAppliedDecisionsPerDay > policy.MaxAppliedDecisions {
		return Policy{}, NewRefusal(CodeInvalidGrant,
			"policy.max_applied_decisions_per_day must be between 0 and policy.max_applied_decisions")
	}
	if policy.MaxAppliedDecisionsPerDay == 0 {
		policy.MaxAppliedDecisionsPerDay = DefaultMaxAppliedDecisionsPerDay
		if policy.MaxAppliedDecisionsPerDay > policy.MaxAppliedDecisions {
			policy.MaxAppliedDecisionsPerDay = policy.MaxAppliedDecisions
		}
	}
	allowed, err := normalizeAllowedDecisions(policy.AllowedDecisions)
	if err != nil {
		return Policy{}, err
	}
	policy.AllowedDecisions = allowed
	return policy, nil
}

func normalizeAllowedDecisions(decisions []string) ([]string, error) {
	if len(decisions) == 0 {
		return []string{DecisionApprove, DecisionRevise, DecisionReject}, nil
	}
	seen := make(map[string]struct{}, len(decisions))
	out := make([]string, 0, len(decisions))
	for _, decision := range decisions {
		trimmed := strings.TrimSpace(decision)
		switch trimmed {
		case DecisionApprove, DecisionRevise, DecisionReject:
		default:
			return nil, NewRefusal(CodeInvalidGrant,
				"policy.allowed_decisions must be a subset of approve, revise, reject")
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	sort.Strings(out)
	return out, nil
}

// PolicyAllowsDecision reports whether the normalized policy permits decision.
func PolicyAllowsDecision(policy Policy, decision string) bool {
	for _, allowed := range policy.AllowedDecisions {
		if allowed == decision {
			return true
		}
	}
	return false
}

// Validate builds the normalized grant. It is the single place a grant's
// shape is decided, so repository writes cannot accept a shape the tool
// would have rejected.
func (in CreateGrantInput) Validate() (*Grant, error) {
	if strings.TrimSpace(in.DelegatorUserID) == "" {
		return nil, NewRefusal(CodeGrantRequiresHuman,
			"delegation grants may only be created by a human on the external surface")
	}
	if in.DelegatorKind != DelegatorKindUser && in.DelegatorKind != DelegatorKindSingleUserOwner {
		return nil, NewRefusal(CodeGrantRequiresHuman, "the delegator identity is not a human owner")
	}
	if strings.TrimSpace(in.WorkspaceID) == "" {
		return nil, NewRefusal(CodeInvalidGrant, "workspace_id is required")
	}
	if strings.TrimSpace(in.DelegateProfileID) == "" {
		return nil, NewRefusal(CodeInvalidGrant, "delegate_profile_id is required")
	}
	mode := strings.TrimSpace(in.Mode)
	if mode != ModeShadow && mode != ModeActive {
		return nil, NewRefusal(CodeInvalidGrant, "mode must be shadow or active")
	}
	subjects, err := NormalizeSubjects(in.Subjects)
	if err != nil {
		return nil, err
	}
	policy, err := NormalizePolicy(in.Policy)
	if err != nil {
		return nil, err
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if !in.ExpiresAt.After(now) {
		return nil, NewRefusal(CodeInvalidGrant, "expires_at must be in the future")
	}
	if in.ExpiresAt.After(now.Add(MaximumGrantWindow)) {
		return nil, NewRefusal(CodeInvalidGrant, "expires_at must be at most 30 days ahead")
	}
	grant := &Grant{
		DelegatorUserID:   strings.TrimSpace(in.DelegatorUserID),
		DelegatorKind:     in.DelegatorKind,
		WorkspaceID:       strings.TrimSpace(in.WorkspaceID),
		DelegateProfileID: strings.TrimSpace(in.DelegateProfileID),
		DelegateTaskID:    strings.TrimSpace(in.DelegateTaskID),
		Subjects:          subjects,
		Mode:              mode,
		Policy:            policy,
		ExpiresAt:         in.ExpiresAt.UTC(),
		CreatedAt:         now.UTC(),
	}
	grant.PolicyVersion = PolicyVersion(grant)
	return grant, nil
}

// PolicyVersion is a stable digest of the authority a grant conveys. It is
// stored on the grant and copied onto every decision so an audit reader can
// prove which authority produced a decision without a policy history table.
func PolicyVersion(grant *Grant) string {
	type canonical struct {
		WorkspaceID       string   `json:"workspace_id"`
		DelegateProfileID string   `json:"delegate_profile_id"`
		DelegateTaskID    string   `json:"delegate_task_id"`
		Subjects          []string `json:"subjects"`
		Mode              string   `json:"mode"`
		Policy            Policy   `json:"policy"`
	}
	payload, _ := json.Marshal(canonical{
		WorkspaceID:       grant.WorkspaceID,
		DelegateProfileID: grant.DelegateProfileID,
		DelegateTaskID:    grant.DelegateTaskID,
		Subjects:          grant.Subjects,
		Mode:              grant.Mode,
		Policy:            grant.Policy,
	})
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ValidateReason enforces the policy's minimum reason length for one decision.
func ValidateReason(policy Policy, decision, reason string) error {
	trimmed := strings.TrimSpace(reason)
	if len([]rune(trimmed)) < policy.RequireReasonMinChars {
		return NewRefusal(CodePolicyRefused,
			"a reason of at least %d characters is required", policy.RequireReasonMinChars)
	}
	if !PolicyAllowsDecision(policy, decision) {
		return NewRefusal(CodePolicyRefused, "the grant policy does not allow the %s decision", decision)
	}
	return nil
}

// DecisionSubject describes the exact subject revision a decision applies to
// and the producing identity recorded for it.
type DecisionSubject struct {
	Kind     string
	ID       string
	Revision string
	// ProducingSessionID and ProducingProfileID are the recorded author of the
	// exact subject revision. An empty value fails the delegated path closed.
	ProducingSessionID string
	ProducingProfileID string
}

// String renders a decision subject for logs.
func (s DecisionSubject) String() string {
	return fmt.Sprintf("%s:%s@%s", s.Kind, s.ID, s.Revision)
}
