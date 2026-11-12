// Package move contains the transport-neutral contract for a one-shot
// workflow-step move. It deliberately has no task, persistence, or
// orchestrator dependencies so every move entry point can share the same
// normalization and validation rules.
package move

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// EntryOptions are one-shot options applied when a task enters a workflow
// step. They do not modify the target step's durable configuration.
//
// The pointer to EntryOptions is the optional nested entry_options value on a
// move request. NormalizeEntryOptions returns nil when the value is empty.
type EntryOptions struct {
	ResetContext bool   `json:"reset_context,omitempty"`
	Instructions string `json:"instructions,omitempty"`
	// SkipStepPrompt suppresses the destination step's configured prompt (and
	// its task-description fallback) for this one entry. With instructions, the
	// agent auto-starts a turn carrying only those instructions; without
	// instructions, no turn starts and the task lands idle.
	SkipStepPrompt bool `json:"skip_step_prompt,omitempty"`
	// SessionID names the recipient session for this entry only. It takes
	// precedence over the step's primary-session designation and start policy
	// for one entry without changing the durable step configuration.
	SessionID string `json:"session_id,omitempty"`
	// NewSession forces a fresh session with the step's profile for this entry,
	// regardless of the step's start policy.
	NewSession bool `json:"new_session,omitempty"`
	// Handoff, when non-nil, enables a move handoff for this entry: the entry
	// prompt is led by a handoff extracted from the session active before the
	// move, regardless of the cache estimate.
	Handoff *HandoffOptions `json:"handoff,omitempty"`
}

// UnmarshalJSON keeps all request transports fail-closed when a caller sends
// a misspelled or otherwise unsupported option. Without a typed decoder,
// encoding/json silently drops unknown fields and the move would be accepted
// while applying a different contract than the caller requested.
func (o *EntryOptions) UnmarshalJSON(data []byte) error {
	type entryOptions EntryOptions
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var decoded entryOptions
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	var extra interface{}
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	*o = EntryOptions(decoded)
	return nil
}

// StepEntryOptions is the explicit workflow-step vocabulary for the nested
// entry_options value. It is an alias so transports do not need duplicate
// shapes while callers can use the name that matches their boundary.
type StepEntryOptions = EntryOptions

// Options is a short vocabulary alias for callers that refer to the nested
// value as move options.
type Options = EntryOptions

// MoveChange describes whether a move changes the workflow step or only its
// position metadata. Entry options are meaningful only for Step changes.
type MoveChange string

const (
	MoveChangeNone         MoveChange = "none"
	MoveChangePositionOnly MoveChange = "position_only"
	MoveChangeStep         MoveChange = "step"
)

// HasOverrides reports whether options contain at least one effective value.
// Whitespace-only strings are treated as absent, matching normalization.
func HasOverrides(options *EntryOptions) bool {
	return normalizedCopy(options) != nil
}

// HasOverrides reports whether this value contains at least one effective
// entry option.
func (o *EntryOptions) HasOverrides() bool {
	return HasOverrides(o)
}

// DecodeEntryOptionsJSON decodes a persisted entry payload strictly. Unknown
// fields and trailing JSON are rejected so corrupted or newer payloads cannot
// be silently treated as an option-less move.
func DecodeEntryOptionsJSON(encoded []byte) (*EntryOptions, error) {
	trimmed := bytes.TrimSpace(encoded)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("{}")) {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("workflow move entry options must be a JSON object")
	}
	for _, field := range []string{"reset_context", "instructions", "skip_step_prompt", "session_id", "new_session", "handoff"} {
		if raw, ok := fields[field]; ok && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return nil, fmt.Errorf("workflow move entry option %s cannot be null", field)
		}
	}
	var options EntryOptions
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&options); err != nil {
		return nil, err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("multiple JSON values")
		}
		return nil, err
	}
	if !options.HasOverrides() {
		return nil, nil
	}
	return &options, nil
}

// EncodeEntryOptionsJSON encodes one-shot move options for the pending marker.
// It round-trips with DecodeEntryOptionsJSON: option-less input encodes to the
// empty object, which decode treats as an ordinary move.
func EncodeEntryOptionsJSON(options *EntryOptions) (json.RawMessage, error) {
	normalized := normalizedCopy(options)
	if normalized == nil {
		return json.RawMessage("{}"), nil
	}
	return json.Marshal(normalized)
}

func normalizedCopy(options *EntryOptions) *EntryOptions {
	if options == nil {
		return nil
	}
	copy := *options
	copy.Instructions = strings.TrimSpace(copy.Instructions)
	copy.SessionID = strings.TrimSpace(copy.SessionID)
	copy.Handoff = normalizedHandoff(options.Handoff)
	if emptyEntryOptions(&copy) {
		return nil
	}
	return &copy
}

// normalizedHandoff trims the handoff fields and normalizes the discovery
// scope. A non-nil handoff is preserved even when every field is empty: its
// presence is what enables a move handoff.
func normalizedHandoff(handoff *HandoffOptions) *HandoffOptions {
	if handoff == nil {
		return nil
	}
	copy := *handoff
	copy.Discovery = NormalizeHandoffDiscovery(copy.Discovery)
	if len(copy.AttachedSessionIDs) > 0 {
		trimmed := make([]string, 0, len(copy.AttachedSessionIDs))
		for _, id := range copy.AttachedSessionIDs {
			trimmed = append(trimmed, strings.TrimSpace(id))
		}
		copy.AttachedSessionIDs = trimmed
	}
	return &copy
}

// emptyEntryOptions reports whether nothing effective is set. It replaces the
// former struct comparison, which no longer compiles now that the struct holds
// a pointer and a slice.
func emptyEntryOptions(options *EntryOptions) bool {
	if options == nil {
		return true
	}
	return !options.ResetContext &&
		options.Instructions == "" &&
		!options.SkipStepPrompt &&
		options.SessionID == "" &&
		!options.NewSession &&
		options.Handoff == nil
}
