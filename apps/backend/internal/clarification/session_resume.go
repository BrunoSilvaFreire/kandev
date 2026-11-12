package clarification

import (
	"context"
	"strings"
	"time"

	taskmodels "github.com/kandev/kandev/internal/task/models"
)

// sessionResumeHandlerTimeout bounds the orchestrator's approval work
// (authorization, eligibility, extraction, reset, prompt) when it runs
// detached from the HTTP response that answered the bundle.
const sessionResumeHandlerTimeout = 5 * time.Minute

// SessionResumeHandler applies a cross-task resume approval decision. It is
// implemented by the orchestrator and injected into the Resolver. The resolver
// authorizes the bundle's target task before calling it; the handler applies
// the human's target-write check and records the terminal outcome.
type SessionResumeHandler interface {
	ResolveSessionResumeApproval(ctx context.Context, callerTaskID, approvalID, decision string) error
	ExpireSessionResumeApproval(ctx context.Context, callerTaskID, approvalID string) error
}

// SessionResumeQuestion returns the fixed single question of a cross-task
// resume approval bundle. The option IDs are the stable decisions the resolver
// forwards; the labels are English placeholders the web card replaces with
// localized copy, mirroring the approval and continuation cards.
func SessionResumeQuestion() Question {
	return Question{
		ID:     SessionResumeQuestionID,
		Title:  "Approve cross-task resume?",
		Prompt: "An agent asked to resume a session outside its own task tree. Approve only if you intend to let it continue that session.",
		Options: []Option{
			{ID: SessionResumeDecisionApprove, Label: "Approve resume", Description: "Resume the target session with the requested handoff."},
			{ID: SessionResumeDecisionReject, Label: "Reject", Description: "Do not resume the target session."},
		},
	}
}

// IsSessionResumeBundle reports whether msgs belong to a cross-task resume
// approval request.
func IsSessionResumeBundle(msgs []*taskmodels.Message) bool {
	return sessionResumeMetaFromMessages(msgs) != nil
}

// sessionResumeMetaFromMessages extracts the approval metadata persisted on the
// bundle's messages. It returns nil for any other bundle.
func sessionResumeMetaFromMessages(msgs []*taskmodels.Message) *SessionResumeMeta {
	for _, m := range msgs {
		if m == nil || m.Metadata == nil {
			continue
		}
		raw, ok := m.Metadata["session_resume"]
		if !ok {
			continue
		}
		if meta := decodeSessionResumeMeta(raw); meta != nil {
			return meta
		}
	}
	return nil
}

func decodeSessionResumeMeta(raw any) *SessionResumeMeta {
	switch v := raw.(type) {
	case *SessionResumeMeta:
		if v == nil || strings.TrimSpace(v.ApprovalID) == "" {
			return nil
		}
		return v
	case SessionResumeMeta:
		if strings.TrimSpace(v.ApprovalID) == "" {
			return nil
		}
		return &v
	case map[string]any:
		meta := &SessionResumeMeta{}
		meta.ApprovalID, _ = v["approval_id"].(string)
		meta.CallerTaskID, _ = v["caller_task_id"].(string)
		meta.CallerSessionID, _ = v["caller_session_id"].(string)
		meta.CallerTaskTitle, _ = v["caller_task_title"].(string)
		meta.TargetTaskID, _ = v["target_task_id"].(string)
		meta.TargetSessionID, _ = v["target_session_id"].(string)
		meta.TargetSessionName, _ = v["target_session_name"].(string)
		meta.InstructionsPreview, _ = v["instructions_preview"].(string)
		meta.Discovery, _ = v["discovery"].(string)
		meta.RequestedAt, _ = v["requested_at"].(string)
		meta.ExpiresAt, _ = v["expires_at"].(string)
		if ids, ok := v["attached_session_ids"].([]any); ok {
			for _, id := range ids {
				if value, ok := id.(string); ok && value != "" {
					meta.AttachedSessionIDs = append(meta.AttachedSessionIDs, value)
				}
			}
		}
		if strings.TrimSpace(meta.ApprovalID) == "" {
			return nil
		}
		return meta
	default:
		return nil
	}
}

// validateSessionResumeBundle enforces the fixed shape of a cross-task resume
// approval request.
func validateSessionResumeBundle(questions []Question, meta *SessionResumeMeta) error {
	if meta == nil {
		return nil
	}
	if strings.TrimSpace(meta.ApprovalID) == "" {
		return newValidationError("session_resume bundle requires an approval id")
	}
	if strings.TrimSpace(meta.CallerTaskID) == "" || strings.TrimSpace(meta.TargetSessionID) == "" {
		return newValidationError("session_resume bundle requires caller and target identities")
	}
	if len(questions) != 1 {
		return newValidationError("session_resume bundle must have exactly one question")
	}
	q := questions[0]
	if q.ID != SessionResumeQuestionID {
		return newValidationError("session_resume bundle question id must be %q", SessionResumeQuestionID)
	}
	valid := map[string]bool{
		SessionResumeDecisionApprove: false,
		SessionResumeDecisionReject:  false,
	}
	for _, opt := range q.Options {
		if _, ok := valid[opt.ID]; ok {
			valid[opt.ID] = true
		}
	}
	for id, seen := range valid {
		if !seen {
			return newValidationError("session_resume bundle is missing option %q", id)
		}
	}
	return nil
}

// sessionResumeDecision extracts the selected decision from a validated
// outcome.
func sessionResumeDecision(outcome Outcome) (string, error) {
	if outcome.Rejected || len(outcome.Answers) != 1 {
		return "", newValidationError("session_resume bundle expects exactly one answer")
	}
	selected := outcome.Answers[0].SelectedOptions
	if len(selected) != 1 {
		return "", newValidationError("session_resume answer must select exactly one decision")
	}
	switch selected[0] {
	case SessionResumeDecisionApprove, SessionResumeDecisionReject:
		return selected[0], nil
	default:
		return "", newValidationError("session_resume answer references unknown decision %q", selected[0])
	}
}

// SessionResumeExpired reports whether the approval metadata is past its
// bounded lifetime.
func SessionResumeExpired(meta *SessionResumeMeta, now time.Time) bool {
	if meta == nil || strings.TrimSpace(meta.ExpiresAt) == "" {
		return false
	}
	expiresAt, err := time.Parse(time.RFC3339, meta.ExpiresAt)
	if err != nil {
		return false
	}
	return !now.Before(expiresAt)
}
