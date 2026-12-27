// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: ask a person before one task's agent resumes another task's session,
// then run the approved resume.
// Caveats: error text shown to the requester must stay free of internal details.

package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/task/models"
	"go.uber.org/zap"
)

// Cross-task resume approval failures. They are user-actionable request
// outcomes, not internal incidents.
var (
	ErrSessionResumeApprovalNotFound    = errors.New("session resume approval not found")
	ErrSessionResumeCrossWorkspace      = errors.New("session resume approval requires the same workspace")
	ErrSessionResumeApprovalUnavailable = errors.New("session resume approval service is unavailable")
	ErrSessionResumeApprovalTargetStale = errors.New("session resume approval target is no longer eligible")
	ErrSessionResumeApprovalUnapproved  = errors.New("session resume approval is not pending")
)

const (
	maxResumeHandoffInstructionsBytes   = 32 * 1024
	sessionResumeApprovalLockShardCount = 64
	sessionResumePreviewRuneLimit       = 500
	sessionResumeApprovalHandlerTimeout = 5 * time.Minute
	sessionResumeApprovalNotifyType     = "status"
	sessionResumeApprovalNotifyKey      = "session_resume_approval_id"
)

// sessionResumeApprovalLocks serializes request creation and resolution per
// approval id inside this process. The backend is a single writer for these
// records, so a sharded mutex is sufficient to keep duplicate retries and a
// concurrent approval from creating two bundles.
var sessionResumeApprovalLocks [sessionResumeApprovalLockShardCount]sync.Mutex

func sessionResumeApprovalLock(approvalID string) *sync.Mutex {
	sum := sha256.Sum256([]byte(approvalID))
	return &sessionResumeApprovalLocks[int(sum[0])%sessionResumeApprovalLockShardCount]
}

// RequestSessionResumeApproval validates and durably records a cross-task
// resume request on the target session. It returns the existing record for a
// duplicate retry instead of creating another approval.
func (s *Service) RequestSessionResumeApproval(
	ctx context.Context,
	callerTaskID, callerSessionID, targetSessionID string,
	req HandoffRequest,
) (clarification.SessionResumeApprovalRecord, error) {
	if s.messageCreator == nil || s.repo == nil {
		return clarification.SessionResumeApprovalRecord{}, ErrSessionResumeApprovalUnavailable
	}
	if strings.TrimSpace(callerTaskID) == "" || strings.TrimSpace(callerSessionID) == "" ||
		strings.TrimSpace(targetSessionID) == "" {
		return clarification.SessionResumeApprovalRecord{}, fmt.Errorf("caller task, caller session, and target session are required")
	}
	callerTask, err := s.repo.GetTask(ctx, callerTaskID)
	if err != nil || callerTask == nil {
		return clarification.SessionResumeApprovalRecord{}, fmt.Errorf("caller task not found: %w", err)
	}
	callerSession, err := s.repo.GetTaskSession(ctx, callerSessionID)
	if err != nil || callerSession == nil || callerSession.TaskID != callerTaskID {
		return clarification.SessionResumeApprovalRecord{}, fmt.Errorf("caller session not found")
	}
	targetSession, err := s.repo.GetTaskSession(ctx, targetSessionID)
	if err != nil || targetSession == nil {
		return clarification.SessionResumeApprovalRecord{}, fmt.Errorf("target session not found")
	}
	targetTask, err := s.repo.GetTask(ctx, targetSession.TaskID)
	if err != nil || targetTask == nil {
		return clarification.SessionResumeApprovalRecord{}, fmt.Errorf("target task not found")
	}
	if callerTask.WorkspaceID != "" && targetTask.WorkspaceID != "" &&
		callerTask.WorkspaceID != targetTask.WorkspaceID {
		return clarification.SessionResumeApprovalRecord{}, ErrSessionResumeCrossWorkspace
	}
	if err := s.validateHandoffRequest(ctx, targetSession, req); err != nil {
		return clarification.SessionResumeApprovalRecord{}, err
	}

	normalized := req.normalize()
	if len([]byte(normalized.Instructions)) > maxResumeHandoffInstructionsBytes {
		return clarification.SessionResumeApprovalRecord{}, orchestratorHandoffValidationError("instructions exceeds the 32 KiB limit")
	}
	approvalID := sessionResumeApprovalID(callerTaskID, callerSessionID, targetSessionID, normalized)

	lock := sessionResumeApprovalLock(approvalID)
	lock.Lock()
	defer lock.Unlock()

	record, found, err := s.readSessionResumeApproval(ctx, callerTaskID, approvalID)
	if err != nil {
		return clarification.SessionResumeApprovalRecord{}, err
	}
	if found {
		if record.Status == clarification.SessionResumeStatusPending && !sessionResumeApprovalNow().Before(record.ExpiresAt) {
			s.expireSessionResumeApprovalLocked(ctx, &record)
			return record, nil
		}
		return record, nil
	}

	now := sessionResumeApprovalNow().UTC()
	record = clarification.SessionResumeApprovalRecord{
		ApprovalID:         approvalID,
		CallerTaskID:       callerTaskID,
		CallerSessionID:    callerSessionID,
		TargetTaskID:       targetSession.TaskID,
		TargetSessionID:    targetSessionID,
		Instructions:       normalized.Instructions,
		AttachedSessionIDs: append([]string(nil), normalized.AttachedSessionIDs...),
		Discovery:          normalized.Discovery,
		Status:             clarification.SessionResumeStatusPending,
		RequestedAt:        now,
		ExpiresAt:          now.Add(clarification.SessionResumeApprovalExpiry),
	}
	if identity, ok := authn.IdentityFromContext(ctx); ok {
		record.RequesterUserID = identity.UserID
	}
	if err := s.writeSessionResumeApproval(ctx, record); err != nil {
		return clarification.SessionResumeApprovalRecord{}, err
	}
	if err := s.createSessionResumeApprovalBundle(ctx, callerTask, targetTask, callerSession, targetSession, record); err != nil {
		_, _ = s.repo.RemoveTaskMetadataKey(ctx, callerTaskID, sessionResumeApprovalMetadataKey(approvalID))
		return clarification.SessionResumeApprovalRecord{}, err
	}
	return record, nil
}

// GetSessionResumeApproval reads one caller-owned approval record and applies
// lazy expiry. It never reads the target transcript.
func (s *Service) GetSessionResumeApproval(
	ctx context.Context,
	callerTaskID, approvalID string,
) (clarification.SessionResumeApprovalRecord, error) {
	if strings.TrimSpace(callerTaskID) == "" || strings.TrimSpace(approvalID) == "" {
		return clarification.SessionResumeApprovalRecord{}, ErrSessionResumeApprovalNotFound
	}
	if err := s.authorizeTask(ctx, callerTaskID); err != nil {
		return clarification.SessionResumeApprovalRecord{}, err
	}
	lock := sessionResumeApprovalLock(approvalID)
	lock.Lock()
	defer lock.Unlock()
	record, found, err := s.readSessionResumeApproval(ctx, callerTaskID, approvalID)
	if err != nil || !found {
		if err != nil {
			return clarification.SessionResumeApprovalRecord{}, err
		}
		return clarification.SessionResumeApprovalRecord{}, ErrSessionResumeApprovalNotFound
	}
	if record.Status == clarification.SessionResumeStatusPending && !sessionResumeApprovalNow().Before(record.ExpiresAt) {
		s.expireSessionResumeApprovalLocked(ctx, &record)
	}
	return record, nil
}

// ResolveSessionResumeApproval applies the human approve/reject decision. It
// records the approver, executes at most once, and notifies the requester.
func (s *Service) ResolveSessionResumeApproval(
	ctx context.Context,
	callerTaskID, approvalID, decision string,
) error {
	if decision != clarification.SessionResumeDecisionApprove &&
		decision != clarification.SessionResumeDecisionReject {
		return fmt.Errorf("unknown session resume decision %q", decision)
	}
	lock := sessionResumeApprovalLock(approvalID)
	lock.Lock()
	defer lock.Unlock()

	record, found, err := s.readSessionResumeApproval(ctx, callerTaskID, approvalID)
	if err != nil || !found {
		if err != nil {
			return err
		}
		return ErrSessionResumeApprovalNotFound
	}
	if record.Status != clarification.SessionResumeStatusPending {
		// A retried delivery of the same decision is a no-op, not a second
		// resume. The resolver still finalizes the bundle.
		return nil
	}
	if !sessionResumeApprovalNow().Before(record.ExpiresAt) {
		s.expireSessionResumeApprovalLocked(ctx, &record)
		return nil
	}
	identity, _ := authn.IdentityFromContext(ctx)
	if strings.TrimSpace(identity.UserID) == "" {
		return fmt.Errorf("session resume approval requires an authenticated human")
	}
	if err := s.authorizeSessionPrompt(ctx, record.TargetSessionID); err != nil {
		return err
	}
	record.ApproverUserID = identity.UserID

	if decision == clarification.SessionResumeDecisionReject {
		now := sessionResumeApprovalNow().UTC()
		record.Status = clarification.SessionResumeStatusRejected
		record.ResolvedAt = now
		record.Outcome = "rejected"
		if err := s.writeSessionResumeApproval(ctx, record); err != nil {
			return err
		}
		s.notifySessionResumeRequester(ctx, record, "Session resume request rejected.")
		return nil
	}

	now := sessionResumeApprovalNow().UTC()
	record.Status = clarification.SessionResumeStatusApproved
	record.ResolvedAt = now
	record.Outcome = "approved"
	if err := s.writeSessionResumeApproval(ctx, record); err != nil {
		return err
	}
	targetSession, err := s.repo.GetTaskSession(ctx, record.TargetSessionID)
	if err != nil || targetSession == nil {
		return s.failSessionResumeApproval(ctx, record, ErrSessionResumeApprovalTargetStale)
	}
	eligibility := s.validateResumeHandoffEligibility
	if s.sessionResumeEligibility != nil {
		eligibility = s.sessionResumeEligibility
	}
	if err := eligibility(ctx, targetSession); err != nil {
		if errors.Is(err, ErrSessionNotEligible) {
			return s.failSessionResumeApproval(ctx, record, ErrSessionResumeApprovalTargetStale)
		}
		return s.failSessionResumeApproval(ctx, record, err)
	}
	resume := s.ResumeWithHandoff
	if s.sessionResumeExecutor != nil {
		resume = s.sessionResumeExecutor
	}
	result, err := resume(ctx, record.TargetSessionID, HandoffRequest{
		Instructions:       record.Instructions,
		AttachedSessionIDs: record.AttachedSessionIDs,
		Discovery:          record.Discovery,
	})
	if err != nil {
		return s.failSessionResumeApproval(ctx, record, err)
	}
	record.Status = clarification.SessionResumeStatusExecuted
	record.ResolvedAt = sessionResumeApprovalNow().UTC()
	record.Outcome = "executed"
	if !result.Sent {
		record.Outcome = "resume dispatched without prompt"
	}
	if err := s.writeSessionResumeApproval(ctx, record); err != nil {
		return err
	}
	s.notifySessionResumeRequester(ctx, record, "Session resume request executed.")
	return nil
}

// ExpireSessionResumeApproval marks a pending request expired and removes its
// bundle from the inbox through the normal clarification expiry path.
func (s *Service) ExpireSessionResumeApproval(
	ctx context.Context,
	callerTaskID, approvalID string,
) error {
	lock := sessionResumeApprovalLock(approvalID)
	lock.Lock()
	defer lock.Unlock()
	record, found, err := s.readSessionResumeApproval(ctx, callerTaskID, approvalID)
	if err != nil || !found {
		if err != nil {
			return err
		}
		return ErrSessionResumeApprovalNotFound
	}
	if record.Status == clarification.SessionResumeStatusPending {
		s.expireSessionResumeApprovalLocked(ctx, &record)
	}
	return nil
}

func (s *Service) failSessionResumeApproval(
	ctx context.Context,
	record clarification.SessionResumeApprovalRecord,
	cause error,
) error {
	record.Status = clarification.SessionResumeStatusFailed
	record.ResolvedAt = sessionResumeApprovalNow().UTC()
	record.Outcome = "failed"
	record.Error = safeSessionResumeError(cause)
	if err := s.writeSessionResumeApproval(ctx, record); err != nil {
		s.logger.Error("failed to record session resume approval failure",
			zap.String("approval_id", record.ApprovalID), zap.Error(err))
		return err
	}
	s.notifySessionResumeRequester(ctx, record, "Session resume request failed: "+record.Error)
	// The outcome is terminal. Returning nil lets the resolver finalize the
	// bundle instead of restoring a request that can no longer succeed.
	return nil
}

func (s *Service) expireSessionResumeApprovalLocked(
	ctx context.Context,
	record *clarification.SessionResumeApprovalRecord,
) {
	record.Status = clarification.SessionResumeStatusExpired
	record.ResolvedAt = sessionResumeApprovalNow().UTC()
	record.Outcome = "expired"
	if err := s.writeSessionResumeApproval(ctx, *record); err != nil {
		s.logger.Error("failed to record expired session resume approval",
			zap.String("approval_id", record.ApprovalID), zap.Error(err))
	}
	if expirer, ok := s.repo.(interface {
		ExpireActiveClarificationBundle(context.Context, string, string) ([]*models.Message, error)
	}); ok {
		if _, err := expirer.ExpireActiveClarificationBundle(ctx, record.TargetSessionID, record.ApprovalID); err != nil {
			s.logger.Warn("failed to expire session resume approval bundle",
				zap.String("approval_id", record.ApprovalID), zap.Error(err))
		}
	}
	s.notifySessionResumeRequester(ctx, *record, "Session resume request expired.")
}

func (s *Service) readSessionResumeApproval(
	ctx context.Context,
	callerTaskID, approvalID string,
) (clarification.SessionResumeApprovalRecord, bool, error) {
	task, err := s.repo.GetTask(ctx, callerTaskID)
	if err != nil || task == nil {
		return clarification.SessionResumeApprovalRecord{}, false, err
	}
	raw, ok := task.Metadata[sessionResumeApprovalMetadataKey(approvalID)]
	if !ok || raw == nil {
		return clarification.SessionResumeApprovalRecord{}, false, nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return clarification.SessionResumeApprovalRecord{}, false, fmt.Errorf("encode session resume approval record: %w", err)
	}
	var record clarification.SessionResumeApprovalRecord
	if err := json.Unmarshal(encoded, &record); err != nil {
		return clarification.SessionResumeApprovalRecord{}, false, fmt.Errorf("decode session resume approval record: %w", err)
	}
	if record.ApprovalID == "" {
		record.ApprovalID = approvalID
	}
	return record, true, nil
}

func (s *Service) writeSessionResumeApproval(
	ctx context.Context,
	record clarification.SessionResumeApprovalRecord,
) error {
	if err := s.repo.SetTaskMetadataKey(
		ctx, record.CallerTaskID, sessionResumeApprovalMetadataKey(record.ApprovalID), record,
	); err != nil {
		return fmt.Errorf("persist session resume approval: %w", err)
	}
	return nil
}

func (s *Service) createSessionResumeApprovalBundle(
	ctx context.Context,
	callerTask, targetTask *models.Task,
	callerSession, targetSession *models.TaskSession,
	record clarification.SessionResumeApprovalRecord,
) error {
	question := clarification.SessionResumeQuestion()
	options := make([]interface{}, len(question.Options))
	for i, opt := range question.Options {
		options[i] = map[string]interface{}{
			"option_id":   opt.ID,
			"label":       opt.Label,
			"description": opt.Description,
		}
	}
	metadata := map[string]interface{}{
		"pending_id":     record.ApprovalID,
		"question_id":    question.ID,
		"question_index": 0,
		"question_total": 1,
		"status":         "pending",
		"context":        question.Prompt,
		"question": map[string]interface{}{
			"id":      question.ID,
			"title":   question.Title,
			"prompt":  question.Prompt,
			"options": options,
		},
		"session_resume": &clarification.SessionResumeMeta{
			ApprovalID:          record.ApprovalID,
			CallerTaskID:        callerTask.ID,
			CallerSessionID:     callerSession.ID,
			CallerTaskTitle:     callerTask.Title,
			TargetTaskID:        targetTask.ID,
			TargetSessionID:     targetSession.ID,
			TargetSessionName:   targetSession.Name,
			InstructionsPreview: sessionResumePreview(record.Instructions),
			AttachedSessionIDs:  append([]string(nil), record.AttachedSessionIDs...),
			Discovery:           record.Discovery,
			RequestedAt:         record.RequestedAt.UTC().Format(time.RFC3339),
			ExpiresAt:           record.ExpiresAt.UTC().Format(time.RFC3339),
		},
	}
	if err := s.messageCreator.CreateLifecycleSessionMessage(
		ctx, targetTask.ID, question.Prompt, targetSession.ID, "clarification_request", metadata,
	); err != nil {
		return fmt.Errorf("create session resume approval bundle: %w", err)
	}
	return nil
}

func (s *Service) notifySessionResumeRequester(
	ctx context.Context,
	record clarification.SessionResumeApprovalRecord,
	content string,
) {
	if s.messageCreator == nil || record.CallerSessionID == "" {
		return
	}
	notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sessionResumeApprovalHandlerTimeout)
	defer cancel()
	metadata := map[string]interface{}{
		sessionResumeApprovalNotifyKey: record.ApprovalID,
		"status":                       record.Status,
	}
	if err := s.messageCreator.CreateSessionMessage(
		notifyCtx, record.CallerTaskID, content, record.CallerSessionID,
		sessionResumeApprovalNotifyType, s.getActiveTurnID(record.CallerSessionID), metadata, false,
	); err != nil {
		s.logger.Warn("failed to notify session resume requester",
			zap.String("approval_id", record.ApprovalID), zap.Error(err))
	}
}

var sessionResumeApprovalNow = func() time.Time { return time.Now().UTC() }

func sessionResumeApprovalMetadataKey(approvalID string) string {
	return models.MetaKeySessionResumeApprovalPrefix + approvalID
}

func sessionResumeApprovalID(
	callerTaskID, callerSessionID, targetSessionID string,
	req HandoffRequest,
) string {
	payload := struct {
		CallerTaskID       string   `json:"caller_task_id"`
		CallerSessionID    string   `json:"caller_session_id"`
		TargetSessionID    string   `json:"target_session_id"`
		Instructions       string   `json:"instructions"`
		AttachedSessionIDs []string `json:"attached_session_ids"`
		Discovery          string   `json:"discovery"`
	}{
		CallerTaskID: callerTaskID, CallerSessionID: callerSessionID,
		TargetSessionID: targetSessionID, Instructions: req.normalize().Instructions,
		AttachedSessionIDs: req.normalize().AttachedSessionIDs,
		Discovery:          req.normalize().Discovery,
	}
	encoded, _ := json.Marshal(payload)
	sum := sha256.Sum256(encoded)
	return "resume-" + hex.EncodeToString(sum[:16])
}

func sessionResumePreview(instructions string) string {
	runes := []rune(strings.TrimSpace(instructions))
	if len(runes) <= sessionResumePreviewRuneLimit {
		return string(runes)
	}
	return string(runes[:sessionResumePreviewRuneLimit]) + "..."
}

func safeSessionResumeError(err error) string {
	switch {
	case errors.Is(err, ErrSessionResumeApprovalTargetStale), errors.Is(err, ErrSessionNotEligible):
		return "target session is no longer eligible"
	case errors.Is(err, ErrSessionRecoveryRequired):
		return "target session must be recovered first"
	case errors.Is(err, ErrProviderUnavailable):
		return "target provider is unavailable"
	case errors.Is(err, ErrInvalidHandoffRequest):
		return "handoff request is invalid"
	case errors.Is(err, ErrExtractionFailed), errors.Is(err, ErrResumeHandoffEmpty):
		return "handoff extraction failed"
	default:
		return "resume failed"
	}
}

func orchestratorHandoffValidationError(message string) error {
	return fmt.Errorf("%w: %s", ErrInvalidHandoffRequest, message)
}
