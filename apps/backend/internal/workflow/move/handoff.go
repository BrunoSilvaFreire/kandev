package move

import (
	"errors"
	"strings"

	"github.com/kandev/kandev/internal/workflow/models"
)

// Handoff discovery scopes. Empty input normalizes to HandoffDiscoveryNone, so
// every caller shares the same default and "no material beyond the source
// transcript" is the fail-closed baseline.
const (
	HandoffDiscoveryNone    = "none"
	HandoffDiscoveryTask    = "task"
	HandoffDiscoveryRelated = "related"
)

// MaxHandoffAttachedSessions is the largest number of same-task sessions a
// user may attach to one handoff.
const MaxHandoffAttachedSessions = 3

// Handoff validation reasons. They form a closed, non-sensitive set so error
// messages never echo user input or session identifiers.
const (
	HandoffInvalidUnknownDiscovery    = "unknown_discovery"
	HandoffInvalidTooManyAttachments  = "too_many_attachments"
	HandoffInvalidDuplicateAttachment = "duplicate_attachment"
	HandoffInvalidSourceAttached      = "source_attached"
	HandoffInvalidAttachmentNotFound  = "attachment_not_found"
	HandoffInvalidAttachmentOtherTask = "attachment_other_task"
)

// ErrInvalidHandoffRequest classifies every rejected handoff request shape. It
// is the single sentinel HTTP, MCP, and move callers map to their own
// validation error code.
var ErrInvalidHandoffRequest = errors.New("invalid handoff request")

// HandoffOptions are the handoff choices shared by resume, draft, MCP, and move
// entry options. It mirrors the non-instruction fields of the orchestrator's
// HandoffRequest so one validation function covers every caller. It is an alias
// of the workflow-step routing type so a move overlay can carry it without a
// package cycle.
type HandoffOptions = models.StepHandoffOptions

// HandoffRequestError reports one rejected handoff shape. Reason is a closed
// constant; no caller values are included.
type HandoffRequestError struct {
	Reason string
}

func (e HandoffRequestError) Error() string {
	return "invalid handoff request: " + e.Reason
}

func (e HandoffRequestError) Unwrap() error {
	return ErrInvalidHandoffRequest
}

// NormalizeHandoffDiscovery maps an absent or whitespace-only discovery scope
// to "none". Unknown values are returned unchanged so validation rejects them.
func NormalizeHandoffDiscovery(discovery string) string {
	trimmed := strings.TrimSpace(discovery)
	if trimmed == "" {
		return HandoffDiscoveryNone
	}
	return trimmed
}

// ValidateHandoffRequestShape applies the shared handoff rules that need no task
// data: a known discovery scope, at most MaxHandoffAttachedSessions distinct
// attachments, and never the source session itself. sourceSessionID may be
// empty when the caller does not know it yet.
func ValidateHandoffRequestShape(discovery string, attachedSessionIDs []string, sourceSessionID string) error {
	switch NormalizeHandoffDiscovery(discovery) {
	case HandoffDiscoveryNone, HandoffDiscoveryTask, HandoffDiscoveryRelated:
	default:
		return HandoffRequestError{Reason: HandoffInvalidUnknownDiscovery}
	}
	if len(attachedSessionIDs) > MaxHandoffAttachedSessions {
		return HandoffRequestError{Reason: HandoffInvalidTooManyAttachments}
	}
	seen := make(map[string]struct{}, len(attachedSessionIDs))
	for _, id := range attachedSessionIDs {
		if id == "" {
			return HandoffRequestError{Reason: HandoffInvalidDuplicateAttachment}
		}
		if sourceSessionID != "" && id == sourceSessionID {
			return HandoffRequestError{Reason: HandoffInvalidSourceAttached}
		}
		if _, dup := seen[id]; dup {
			return HandoffRequestError{Reason: HandoffInvalidDuplicateAttachment}
		}
		seen[id] = struct{}{}
	}
	return nil
}
