package models

// StepHandoffOptions are the handoff choices a one-shot move entry option can
// carry: extra same-task sessions to attach and the extractor's discovery
// scope. It mirrors the non-instruction fields of the orchestrator handoff
// request.
type StepHandoffOptions struct {
	AttachedSessionIDs []string `json:"attached_session_ids,omitempty"`
	Discovery          string   `json:"discovery,omitempty"`
}

// StepEntryRouting carries one-shot, non-persisted routing overrides for a
// single workflow-step entry. It reaches step entry only through a move option
// overlay onto an in-memory step copy (move.OverlayStep), and is never stored or
// serialized: the WorkflowStep field that holds it is tagged `json:"-"`.
//
// The durable step configuration is never mutated: a recipient or handoff here
// applies to one entry and the step's own profile/start policy is untouched.
type StepEntryRouting struct {
	// ExplicitMove marks a one-shot manual move entry, including moves with no
	// entry options. It permits reclaiming a completion follow-up session.
	ExplicitMove bool
	// SessionID is the user-chosen recipient session for this entry only. When
	// it names a session that is no longer eligible at entry, routing falls
	// back to the step's normal selection.
	SessionID string
	// Handoff, when non-nil, enables a move handoff for this entry: the entry
	// prompt is led by a handoff extracted from SourceSessionID, regardless of
	// the cache estimate.
	Handoff *StepHandoffOptions
	// SourceSessionID is the session active before the move, recorded at step
	// entry. It is the handoff source.
	SourceSessionID string
}
