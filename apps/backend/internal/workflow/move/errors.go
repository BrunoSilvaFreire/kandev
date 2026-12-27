package move

import (
	"errors"
	"fmt"
)

// Stable classification sentinels for move validation. Error messages never
// include option values because instructions may be sensitive user input.
var (
	ErrConflictingInstructions        = errors.New("entry options instructions conflict with legacy prompt")
	ErrEntryOptionsRequireStepChange  = errors.New("entry options require a workflow step change")
	ErrEntryTargetUnavailable         = errors.New("workflow move entry target has no session or auto-start")
	ErrDestinationExecutorUnavailable = errors.New("workflow destination executor is unavailable")
	ErrEntryOptionsUnsupported        = errors.New("workflow move entry options unsupported")
	// ErrEntryTargetIsManual reports agent-facing entry options supplied for a
	// manual target step: one that does not start work on entry (see
	// models.StepRunsOnEntry). Such a step cannot receive a one-shot hand-off,
	// so the caller must move without options and record the instruction
	// elsewhere.
	ErrConflictingEntryRecipient    = errors.New("workflow move entry options choose both a session and a new session")
	ErrHandoffWithoutDelivery       = errors.New("workflow move handoff has nothing to deliver")
	ErrRecipientSessionUnavailable  = errors.New("workflow move recipient session is not available")
	ErrEntryTargetIsManual          = errors.New("the target workflow step does not start an agent on entry; omit prompt/entry_options and record the instruction in the task description or plan")
	ErrMoveConflict                 = errors.New("another workflow move is already pending")
	ErrPermanentPendingMoveMismatch = errors.New("pending workflow move is permanently invalid")
	// ErrPendingMoveActiveSession is transient: a deferred move must remain
	// queued until every session other than its source has stopped running.
	ErrPendingMoveActiveSession = errors.New("pending workflow move has another active session")
)

// ConflictingInstructionsError reports that the nested instructions and the
// legacy prompt alias both supplied different values. It intentionally carries
// no user-provided strings.
type ConflictingInstructionsError struct{}

func (ConflictingInstructionsError) Error() string {
	return ErrConflictingInstructions.Error()
}

func (ConflictingInstructionsError) Unwrap() error {
	return ErrConflictingInstructions
}

// EntryOptionsNotAllowedError reports that options were supplied for a move
// which does not change workflow step. Change is a closed, non-sensitive enum.
type EntryOptionsNotAllowedError struct {
	Change MoveChange
}

func (e EntryOptionsNotAllowedError) Error() string {
	if e.Change == MoveChangePositionOnly {
		return "entry options are not allowed for a position-only move"
	}
	return "entry options are not allowed for a move without a workflow step change"
}

func (EntryOptionsNotAllowedError) Unwrap() error {
	return ErrEntryOptionsRequireStepChange
}

// IsEntryOptionValidationError reports whether err is one of the move entry
// option validation failures a caller should surface as a validation error
// rather than an internal fault. It keeps the transport mappings (WS, HTTP,
// MCP, transition failure) in one place as new option rules are added.
func IsEntryOptionValidationError(err error) bool {
	var stale *HandoffStaleError
	switch {
	case errors.As(err, &stale):
		return true
	case errors.Is(err, ErrConflictingInstructions),
		errors.Is(err, ErrEntryOptionsRequireStepChange),
		errors.Is(err, ErrEntryOptionsUnsupported),
		errors.Is(err, ErrEntryTargetUnavailable),
		errors.Is(err, ErrConflictingEntryRecipient),
		errors.Is(err, ErrHandoffWithoutDelivery),
		errors.Is(err, ErrRecipientSessionUnavailable),
		errors.Is(err, ErrInvalidHandoffRequest):
		return true
	default:
		return false
	}
}

// HandoffStaleError refuses to start work from a handoff that was written for
// an older plan revision.
type HandoffStaleError struct {
	Key             string
	HandoffRevision int
	PlanRevision    int
}

func (e *HandoffStaleError) Error() string {
	return fmt.Sprintf("handoff_stale: handoff=%d plan=%d. Write a new handoff, or call reconcile_handoff_kandev for %s.",
		e.HandoffRevision, e.PlanRevision, e.Key)
}
