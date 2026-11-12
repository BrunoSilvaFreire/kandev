package move

import "strings"

// NormalizeEntryOptions trims all string fields, folds the legacy top-level
// prompt into instructions, and returns nil for an empty options object.
//
// The legacy prompt is accepted only when the nested instructions field is
// absent. Supplying both non-blank values is rejected, even when they match,
// so callers use one unambiguous request shape.
func NormalizeEntryOptions(options *EntryOptions, legacyPrompt string) (*EntryOptions, error) {
	legacyPrompt = strings.TrimSpace(legacyPrompt)
	normalized := normalizedCopy(options)
	if normalized == nil {
		normalized = &EntryOptions{}
	}

	if normalized.Instructions != "" && legacyPrompt != "" {
		return nil, &ConflictingInstructionsError{}
	}
	if normalized.Instructions == "" {
		normalized.Instructions = legacyPrompt
	}
	if emptyEntryOptions(normalized) {
		return nil, nil
	}
	return normalized, nil
}

// ValidateEntryOptions rejects agent-facing options for a move that does not
// actually change workflow step. Empty options are always a no-op and remain
// valid for position-only or no-step moves.
func ValidateEntryOptions(options *EntryOptions, change MoveChange) error {
	normalized := normalizedCopy(options)
	if normalized == nil {
		return nil
	}
	if change != MoveChangeStep {
		return &EntryOptionsNotAllowedError{Change: change}
	}
	return validateEntryOptionShape(normalized)
}

// validateEntryOptionShape applies the recipient and handoff rules that need no
// task data. Task-scope rules (recipient belongs to the task, Office
// restrictions, attachments belong to the task and are never the pre-move
// source) are applied by the caller that can read the task.
//
// SessionID names the *recipient*, not the handoff source, so it is not passed
// as the source here: the source is the session active before the move, which
// only the task service can resolve.
func validateEntryOptionShape(options *EntryOptions) error {
	if options.SessionID != "" && options.NewSession {
		return ErrConflictingEntryRecipient
	}
	if options.Handoff == nil {
		return nil
	}
	if options.SkipStepPrompt && options.Instructions == "" {
		// Nothing would be delivered: the entry lands idle, so a handoff could
		// never be sent.
		return ErrHandoffWithoutDelivery
	}
	return ValidateHandoffRequestShape(options.Handoff.Discovery, options.Handoff.AttachedSessionIDs, "")
}
