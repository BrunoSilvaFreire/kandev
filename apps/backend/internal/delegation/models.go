// Package delegation owns the durable contract for delegated approval
// authority: an immutable, time-boxed grant from a human owner to one agent
// profile, the append-only audit ledger of decisions made under it, and the
// separation-of-duties rule that a delegate may never decide its own artifact.
//
// Why this package exists: plan and completion-criteria approvals require a
// human identity, and the completion gate correctly refuses an agent actor.
// Rather than widen that guard (which would turn a repository refusal into a
// forgeable payload check), Kandev adds a second, explicit principal whose
// authority is granted, bounded, audited, and reversible. The task repository
// enforces the rule inside the clarification-claim transaction; this package
// holds the models and validation that both sides share.
package delegation

import "time"

// Grant modes. Shadow records the decision a delegate would take without
// claiming the bundle or changing any subject.
const (
	ModeShadow = "shadow"
	ModeActive = "active"
)

// Decision outcomes recorded in the audit ledger. Only committed decisions
// have rows; a refusal is a counter and a log line, never a decision.
const (
	OutcomeApplied = "applied"
	OutcomeShadow  = "shadow"
)

// Delegator kinds. single_user_owner is recorded when authentication is
// disabled, where the external surface carries the synthetic install owner
// rather than an authenticated identity. It is a truthful attribution, not a
// claim of authentication.
const (
	DelegatorKindUser            = "user"
	DelegatorKindSingleUserOwner = "single_user_owner"
)

// Grant statuses derived from revocation and expiry at read time.
const (
	StatusActive  = "active"
	StatusShadow  = "shadow"
	StatusExpired = "expired"
	StatusRevoked = "revoked"
)

// Decision values. These are the stable option IDs of the fixed approval
// question, so a delegated answer and a human answer share one vocabulary.
const (
	DecisionApprove = "approve"
	DecisionRevise  = "revise"
	DecisionReject  = "reject"
)

// MaximumGrantWindow bounds how far ahead an owner may delegate. A grant with
// no horizon is a permanent transfer of authority and is not accepted.
const MaximumGrantWindow = 30 * 24 * time.Hour

// Policy defaults and hard caps. Values are validated, normalized, and then
// digested into the grant's policy_version, so a decision always cites the
// exact policy that produced it.
const (
	DefaultRequireReasonMinChars     = 20
	DefaultMaxAppliedDecisions       = 50
	MaxAppliedDecisionsCeiling       = 500
	DefaultMaxAppliedDecisionsPerDay = 20
	MaximumPolicyReasonMinChars      = 2000
)

// Policy is the bounded decision policy a grant carries.
type Policy struct {
	RequireReasonMinChars     int      `json:"require_reason_min_chars"`
	MaxAppliedDecisions       int      `json:"max_applied_decisions"`
	MaxAppliedDecisionsPerDay int      `json:"max_applied_decisions_per_day"`
	AllowedDecisions          []string `json:"allowed_decisions"`
}

// Grant is one immutable delegation of approval authority. Revocation is a
// separate append-only fact; a grant is never edited, and promotion from
// shadow to active is revoke + new grant.
type Grant struct {
	ID                string `json:"grant_id"`
	DelegatorUserID   string `json:"delegator_user_id"`
	DelegatorKind     string `json:"delegator_kind"`
	WorkspaceID       string `json:"workspace_id"`
	DelegateProfileID string `json:"delegate_profile_id"`
	// DelegateTaskID optionally narrows the grant to one task's sessions.
	DelegateTaskID string     `json:"delegate_task_id,omitempty"`
	Subjects       []string   `json:"subjects"`
	Mode           string     `json:"mode"`
	Policy         Policy     `json:"policy"`
	PolicyVersion  string     `json:"policy_version"`
	ExpiresAt      time.Time  `json:"expires_at"`
	CreatedAt      time.Time  `json:"created_at"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
	RevokedBy      string     `json:"revoked_by,omitempty"`
}

// Status derives the grant's state at a supplied clock. Expiry and revocation
// are facts, not booleans stored on the row, so this is the only status.
func (g *Grant) Status(now time.Time) string {
	if g == nil {
		return ""
	}
	if g.RevokedAt != nil {
		return StatusRevoked
	}
	if !g.ExpiresAt.After(now) {
		return StatusExpired
	}
	if g.Mode == ModeShadow {
		return StatusShadow
	}
	return StatusActive
}

// AllowsSubject reports whether the grant's allowlist covers subject.
func (g *Grant) AllowsSubject(subject string) bool {
	if g == nil {
		return false
	}
	for _, allowed := range g.Subjects {
		if allowed == subject {
			return true
		}
	}
	return false
}

// Decision is one committed delegated decision. It is append-only: reversals
// are separate rows and the effect is withdrawn on read.
type Decision struct {
	ID                string    `json:"decision_id"`
	GrantID           string    `json:"grant_id"`
	DelegatorUserID   string    `json:"delegator_user_id"`
	DelegatorKind     string    `json:"delegator_kind"`
	WorkspaceID       string    `json:"workspace_id"`
	DelegateProfileID string    `json:"delegate_profile_id"`
	DelegateSessionID string    `json:"delegate_session_id"`
	DelegateTaskID    string    `json:"delegate_task_id"`
	SubjectKind       string    `json:"subject"`
	SubjectID         string    `json:"subject_id"`
	SubjectRevision   string    `json:"subject_revision,omitempty"`
	Decision          string    `json:"decision"`
	Reason            string    `json:"reason"`
	PolicyVersion     string    `json:"policy_version"`
	GrantExpiresAt    time.Time `json:"grant_expires_at"`
	Mode              string    `json:"mode"`
	Outcome           string    `json:"outcome"`
	PendingID         string    `json:"pending_id,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

// Reversal withdraws one decision's authority without editing the decision.
type Reversal struct {
	DecisionID string    `json:"decision_id"`
	ReversedBy string    `json:"reversed_by"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

// ReversedDecision is a decision plus its reversal state for the audit read.
type ReversedDecision struct {
	Decision *Decision `json:"decision"`
	Reversal *Reversal `json:"reversal,omitempty"`
}

// DecisionFilter bounds and selects an audit read.
type DecisionFilter struct {
	WorkspaceID string
	GrantID     string
	TaskID      string
	Subject     string
	Decision    string
	Mode        string
	Outcome     string
	// Reversed selects only reversed (true) or only unreversed (false)
	// decisions. Nil returns both.
	Reversed *bool
	Limit    int
}
