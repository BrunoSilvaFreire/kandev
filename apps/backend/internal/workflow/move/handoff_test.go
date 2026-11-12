package move

import (
	"encoding/json"
	"errors"
	"testing"

	taskmodels "github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/workflow/models"
)

func TestValidateEntryOptionsShape(t *testing.T) {
	cases := []struct {
		name    string
		options *EntryOptions
		wantErr error
	}{
		{name: "empty", options: nil},
		{name: "session only", options: &EntryOptions{SessionID: "s1"}},
		{name: "new session only", options: &EntryOptions{NewSession: true}},
		{name: "handoff with instructions", options: &EntryOptions{Instructions: "go", Handoff: &HandoffOptions{Discovery: "task"}}},
		{name: "session and new session conflict", options: &EntryOptions{SessionID: "s1", NewSession: true}, wantErr: ErrConflictingEntryRecipient},
		{name: "handoff with skip and no instructions", options: &EntryOptions{SkipStepPrompt: true, Handoff: &HandoffOptions{}}, wantErr: ErrHandoffWithoutDelivery},
		{name: "handoff unknown discovery", options: &EntryOptions{Handoff: &HandoffOptions{Discovery: "galaxy"}}, wantErr: ErrInvalidHandoffRequest},
		{name: "handoff too many attachments", options: &EntryOptions{Handoff: &HandoffOptions{AttachedSessionIDs: []string{"a", "b", "c", "d"}}}, wantErr: ErrInvalidHandoffRequest},
		// The recipient is not the handoff source, so attaching a session that
		// happens to equal SessionID is task-scope, not shape-scope: the source
		// is the session active before the move. See
		// move_entry_recipient_test.go for the resolved-source rejection.
		{name: "handoff recipient attached", options: &EntryOptions{SessionID: "s1", Handoff: &HandoffOptions{AttachedSessionIDs: []string{"s1"}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateEntryOptions(tc.options, MoveChangeStep)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("ValidateEntryOptions() error = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("ValidateEntryOptions() error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestOverlayStep_AppliesEntryRouting(t *testing.T) {
	handoff := &HandoffOptions{AttachedSessionIDs: []string{"s2"}, Discovery: "related"}
	step := &models.WorkflowStep{ID: "step-1", Name: "Step", ProfileSessionStartPolicy: taskmodels.WorkflowProfileSessionStartPolicyReuse}

	overlaid := OverlayStep(step, &EntryOptions{SessionID: "s2", Handoff: handoff})
	if overlaid.EntryRouting == nil {
		t.Fatal("EntryRouting was not set")
	}
	if overlaid.EntryRouting.SessionID != "s2" {
		t.Fatalf("SessionID = %q, want s2", overlaid.EntryRouting.SessionID)
	}
	if overlaid.EntryRouting.Handoff != handoff {
		t.Fatal("Handoff option was not carried onto EntryRouting")
	}
	if step.EntryRouting != nil {
		t.Fatal("OverlayStep mutated the original step")
	}
	if overlaid.ProfileSessionStartPolicy != taskmodels.WorkflowProfileSessionStartPolicyReuse {
		t.Fatal("SessionID must not change the start policy")
	}
}

func TestOverlayStep_NewSessionForcesNewStartPolicy(t *testing.T) {
	step := &models.WorkflowStep{ID: "step-1", Name: "Step", ProfileSessionStartPolicy: taskmodels.WorkflowProfileSessionStartPolicyReuse}
	overlaid := OverlayStep(step, &EntryOptions{NewSession: true})
	if overlaid.ProfileSessionStartPolicy != taskmodels.WorkflowProfileSessionStartPolicyNew {
		t.Fatalf("policy = %q, want new", overlaid.ProfileSessionStartPolicy)
	}
	if step.ProfileSessionStartPolicy != taskmodels.WorkflowProfileSessionStartPolicyReuse {
		t.Fatal("OverlayStep mutated the original step policy")
	}
	if overlaid.EntryRouting == nil || !overlaid.EntryRouting.ExplicitMove || overlaid.EntryRouting.SessionID != "" || overlaid.EntryRouting.Handoff != nil {
		t.Fatal("NewSession move must carry only explicit move identity")
	}
}

func TestHasOverrides_WithRoutingFields(t *testing.T) {
	if !HasOverrides(&EntryOptions{SessionID: "s1"}) {
		t.Fatal("SessionID must count as an override")
	}
	if !HasOverrides(&EntryOptions{NewSession: true}) {
		t.Fatal("NewSession must count as an override")
	}
	if !HasOverrides(&EntryOptions{Handoff: &HandoffOptions{}}) {
		t.Fatal("a present empty handoff must count as an override")
	}
	if HasOverrides(&EntryOptions{}) {
		t.Fatal("empty options must not count as an override")
	}
}

func TestDecodeEntryOptionsJSON_LegacyAndNullHandling(t *testing.T) {
	// Legacy marker without the new fields still decodes.
	legacy, err := DecodeEntryOptionsJSON([]byte(`{"instructions":"go"}`))
	if err != nil || legacy == nil || legacy.Instructions != "go" {
		t.Fatalf("legacy decode = %+v, err = %v", legacy, err)
	}
	// Null routing fields are rejected.
	for _, encoded := range []string{`{"session_id":null}`, `{"new_session":null}`, `{"handoff":null}`} {
		if _, err := DecodeEntryOptionsJSON([]byte(encoded)); err == nil {
			t.Fatalf("DecodeEntryOptionsJSON(%s) = nil error, want rejection", encoded)
		}
	}
	// Unknown fields are still rejected.
	if _, err := DecodeEntryOptionsJSON([]byte(`{"bogus":true}`)); err == nil {
		t.Fatal("unknown field must be rejected")
	}
	// New fields round-trip.
	round, err := DecodeEntryOptionsJSON([]byte(`{"session_id":"s2","new_session":false,"handoff":{"attached_session_ids":["s3"],"discovery":"task"}}`))
	if err != nil || round == nil || round.SessionID != "s2" || round.Handoff == nil || round.Handoff.Discovery != "task" {
		t.Fatalf("round-trip decode = %+v, err = %v", round, err)
	}
	encoded, err := EncodeEntryOptionsJSON(round)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatalf("unmarshal encoded: %v", err)
	}
	if _, ok := fields["handoff"]; !ok {
		t.Fatalf("encoded options lost handoff: %s", encoded)
	}
}
