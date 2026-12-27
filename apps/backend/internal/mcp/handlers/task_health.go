// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: MCP tools for task health, profile utilization and resuming a session
// with a handoff.
// Connections: recovery blocks are added by task_health_recovery.go.
// Caveats: error codes match the HTTP route in task/handlers/message_handlers.go.

package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	agentusage "github.com/kandev/kandev/internal/agent/usage"
	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/orchestrator"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
	"github.com/kandev/kandev/internal/task/service"
	ws "github.com/kandev/kandev/pkg/websocket"
	"go.uber.org/zap"
)

// maxResumeHandoffInstructionsBytes mirrors the HTTP route's 32 KiB body cap.
const maxResumeHandoffInstructionsBytes = 32 * 1024

// maxTaskHealthPendingQuestions bounds the pending-question enrichment in one
// task-health response.
const maxTaskHealthPendingQuestions = 50

// SessionHandoffResumer is the orchestrator-owned resume-with-handoff operation
// plus the shared prompt-cache heuristic.
type SessionHandoffResumer interface {
	ResumeWithHandoff(ctx context.Context, sessionID string, req orchestrator.HandoffRequest) (orchestrator.ResumeHandoffResult, error)
	SessionCacheEstimate(ctx context.Context, sessionID string) orchestrator.SessionCacheEstimate
}

// ProfileUsageProvider fetches subscription utilization for one agent profile.
type ProfileUsageProvider interface {
	GetUsage(ctx context.Context, profileID string) (*agentusage.ProviderUsage, error)
}

// SessionResumeApprovalService owns the durable cross-task resume approval
// request and status record.
type SessionResumeApprovalService interface {
	RequestSessionResumeApproval(
		ctx context.Context, callerTaskID, callerSessionID, targetSessionID string, req orchestrator.HandoffRequest,
	) (clarification.SessionResumeApprovalRecord, error)
	GetSessionResumeApproval(
		ctx context.Context, callerTaskID, approvalID string,
	) (clarification.SessionResumeApprovalRecord, error)
}

// SetSessionHandoffResumer wires the resume-with-handoff orchestrator operation.
func (h *Handlers) SetSessionHandoffResumer(resumer SessionHandoffResumer) {
	h.sessionHandoffResumer = resumer
}

// SetSessionResumeApprovalService wires the cross-task resume approval
// request/status service.
func (h *Handlers) SetSessionResumeApprovalService(service SessionResumeApprovalService) {
	h.sessionResumeApprovals = service
}

// SetProfileUsageProvider wires the shared usage adapter for the profile
// utilization tool.
func (h *Handlers) SetProfileUsageProvider(provider ProfileUsageProvider) {
	h.profileUsageProvider = provider
}

func (h *Handlers) registerTaskHealthHandlers(d *guardedMCPDispatcher) {
	d.RegisterFunc(ws.ActionMCPGetTaskHealth, h.handleGetTaskHealth)
	d.RegisterFunc(ws.ActionMCPGetAgentProfileUtilization, h.handleGetAgentProfileUtilization)
	d.RegisterFunc(ws.ActionMCPResumeSessionWithHandoff, h.handleResumeSessionWithHandoff)
	d.RegisterFunc(ws.ActionMCPGetSessionResumeApproval, h.handleGetSessionResumeApproval)
}

type resumeSessionWithHandoffRequest struct {
	SessionID          string   `json:"session_id"`
	Instructions       string   `json:"instructions"`
	AttachedSessionIDs []string `json:"attached_session_ids"`
	Discovery          string   `json:"discovery"`
	CallerTaskID       string   `json:"caller_task_id"`
	CallerSessionID    string   `json:"caller_session_id"`
}

// sessionResumeApprovalRequired is the non-blocking MCP result for a
// cross-task resume that now waits on a human decision.
type sessionResumeApprovalRequired struct {
	Status          string `json:"status"`
	ApprovalID      string `json:"approval_id"`
	PendingID       string `json:"pending_id"`
	CallerTaskID    string `json:"caller_task_id"`
	CallerSessionID string `json:"caller_session_id"`
	TargetTaskID    string `json:"target_task_id"`
	TargetSessionID string `json:"target_session_id"`
	ExpiresAt       string `json:"expires_at"`
	Detail          string `json:"detail"`
}

// handleResumeSessionWithHandoff extracts a resume handoff for an eligible
// session of the caller's task or a direct child task and dispatches it.
func (h *Handlers) handleResumeSessionWithHandoff(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req resumeSessionWithHandoffRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if strings.TrimSpace(req.SessionID) == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "session_id is required", nil)
	}
	if len(req.Instructions) > maxResumeHandoffInstructionsBytes {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "instructions exceeds the 32 KiB limit", nil)
	}
	if h.taskSvc == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "task service is not configured", nil)
	}
	if h.sessionHandoffResumer == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "resume with handoff is unavailable", nil)
	}
	session, err := h.taskSvc.GetTaskSession(ctx, req.SessionID)
	if err != nil || session == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "session not found", nil)
	}
	handoffReq := orchestrator.HandoffRequest{
		Instructions:       req.Instructions,
		AttachedSessionIDs: req.AttachedSessionIDs,
		Discovery:          req.Discovery,
	}
	if !h.sessionWithinCallerReach(ctx, req.CallerTaskID, session.TaskID) {
		return h.requestCrossTaskResumeApproval(ctx, msg, req, session, handoffReq)
	}
	result, err := h.sessionHandoffResumer.ResumeWithHandoff(ctx, req.SessionID, handoffReq)
	if err != nil {
		return h.resumeHandoffErrorResponse(ctx, msg, req.SessionID, err)
	}
	return ws.NewResponse(msg.ID, msg.Action, result)
}

// requestCrossTaskResumeApproval turns an out-of-reach resume into a durable
// human approval request. It never extracts a handoff or resets the target.
func (h *Handlers) requestCrossTaskResumeApproval(
	ctx context.Context,
	msg *ws.Message,
	req resumeSessionWithHandoffRequest,
	targetSession *models.TaskSession,
	handoffReq orchestrator.HandoffRequest,
) (*ws.Message, error) {
	if strings.TrimSpace(req.CallerTaskID) == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "caller_task_id is required", nil)
	}
	if strings.TrimSpace(req.CallerSessionID) == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "caller_session_id is required for a cross-task resume", nil)
	}
	callerTask, callerErr := h.taskSvc.GetTask(ctx, req.CallerTaskID)
	targetTask, targetErr := h.taskSvc.GetTask(ctx, targetSession.TaskID)
	if callerErr != nil || targetErr != nil || callerTask == nil || targetTask == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "task not found", nil)
	}
	if callerTask.WorkspaceID != "" && targetTask.WorkspaceID != "" &&
		callerTask.WorkspaceID != targetTask.WorkspaceID {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeForbidden,
			"cross-workspace session resume is not allowed", nil)
	}
	if h.sessionResumeApprovals == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError,
			"session resume approval service is unavailable", nil)
	}
	record, err := h.sessionResumeApprovals.RequestSessionResumeApproval(
		ctx, req.CallerTaskID, req.CallerSessionID, req.SessionID, handoffReq,
	)
	if err != nil {
		switch {
		case errors.Is(err, orchestrator.ErrSessionResumeCrossWorkspace):
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeForbidden,
				"cross-workspace session resume is not allowed", nil)
		case errors.Is(err, orchestrator.ErrSessionResumeApprovalNotFound),
			errors.Is(err, repoerrors.ErrTaskNotFound), errors.Is(err, sql.ErrNoRows):
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "not found", nil)
		case errors.Is(err, orchestrator.ErrInvalidHandoffRequest):
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "invalid_request",
				map[string]interface{}{"error_code": "invalid_request"})
		default:
			h.logger.Error("failed to create session resume approval",
				zap.String("target_session_id", req.SessionID), zap.Error(err))
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError,
				"failed to create session resume approval", nil)
		}
	}
	status := "approval_required"
	detail := "Cross-task resume requires human approval in the Needs-you Inbox."
	if record.Status != clarification.SessionResumeStatusPending {
		status = record.Status
		detail = "This resume request already reached a terminal status."
	}
	response, responseErr := ws.NewResponse(msg.ID, msg.Action, sessionResumeApprovalRequired{
		Status:          status,
		ApprovalID:      record.ApprovalID,
		PendingID:       record.ApprovalID,
		CallerTaskID:    record.CallerTaskID,
		CallerSessionID: record.CallerSessionID,
		TargetTaskID:    record.TargetTaskID,
		TargetSessionID: record.TargetSessionID,
		ExpiresAt:       record.ExpiresAt.UTC().Format(time.RFC3339),
		Detail:          detail,
	})
	return response, responseErr
}

// handleGetSessionResumeApproval reads one caller-owned approval status.
func (h *Handlers) handleGetSessionResumeApproval(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		ApprovalID   string `json:"approval_id"`
		CallerTaskID string `json:"caller_task_id"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if strings.TrimSpace(req.ApprovalID) == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "approval_id is required", nil)
	}
	if strings.TrimSpace(req.CallerTaskID) == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "caller_task_id is required", nil)
	}
	if h.sessionResumeApprovals == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError,
			"session resume approval service is unavailable", nil)
	}
	record, err := h.sessionResumeApprovals.GetSessionResumeApproval(ctx, req.CallerTaskID, req.ApprovalID)
	if err != nil {
		if errors.Is(err, orchestrator.ErrSessionResumeApprovalNotFound) {
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "approval not found", nil)
		}
		h.logger.Error("failed to read session resume approval", zap.Error(err))
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "failed to read approval", nil)
	}
	return ws.NewResponse(msg.ID, msg.Action, sessionResumeApprovalStatusView(record))
}

// sessionResumeApprovalStatusView omits the full instructions from the status
// response; the inbox preview and caller task record remain the only places
// the full text is available.
func sessionResumeApprovalStatusView(
	record clarification.SessionResumeApprovalRecord,
) map[string]interface{} {
	preview := []rune(strings.TrimSpace(record.Instructions))
	if len(preview) > 500 {
		preview = append(preview[:500], []rune("...")...)
	}
	view := map[string]interface{}{
		"approval_id":          record.ApprovalID,
		"status":               record.Status,
		"caller_task_id":       record.CallerTaskID,
		"caller_session_id":    record.CallerSessionID,
		"target_task_id":       record.TargetTaskID,
		"target_session_id":    record.TargetSessionID,
		"requested_at":         record.RequestedAt.UTC().Format(time.RFC3339),
		"expires_at":           record.ExpiresAt.UTC().Format(time.RFC3339),
		"requester_user_id":    record.RequesterUserID,
		"approver_user_id":     record.ApproverUserID,
		"outcome":              record.Outcome,
		"error":                record.Error,
		"instructions_preview": string(preview),
	}
	if !record.ResolvedAt.IsZero() {
		view["resolved_at"] = record.ResolvedAt.UTC().Format(time.RFC3339)
	}
	return view
}

// sessionWithinCallerReach reports whether the session's task is the caller's
// task or a direct child of it.
func (h *Handlers) sessionWithinCallerReach(ctx context.Context, callerTaskID, sessionTaskID string) bool {
	if callerTaskID == "" {
		return false
	}
	if callerTaskID == sessionTaskID {
		return true
	}
	task, err := h.taskSvc.GetTask(ctx, sessionTaskID)
	if err != nil || task == nil {
		return false
	}
	return task.ParentID == callerTaskID
}

// resumeHandoffErrorResponse maps resume-with-handoff failures to the same
// codes the HTTP route uses.
func (h *Handlers) resumeHandoffErrorResponse(ctx context.Context, msg *ws.Message, sessionID string, err error) (*ws.Message, error) {
	switch {
	case service.IsForbidden(err):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeForbidden, "forbidden", nil)
	case errors.Is(err, repoerrors.ErrTaskNotFound), errors.Is(err, sql.ErrNoRows),
		strings.Contains(err.Error(), "session not found"):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "not found", nil)
	case errors.Is(err, orchestrator.ErrSessionNotEligible):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "not_eligible",
			map[string]interface{}{"error_code": "not_eligible"})
	case errors.Is(err, orchestrator.ErrSessionRecoveryRequired):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeConflict, recoveryRequiredCode, recoveryRequiredDetails(err))
	case errors.Is(err, orchestrator.ErrInvalidHandoffRequest):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "invalid_request",
			map[string]interface{}{"error_code": "invalid_request"})
	case errors.Is(err, orchestrator.ErrProviderUnavailable):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "provider_unavailable",
			map[string]interface{}{"error_code": "provider_unavailable"})
	case errors.Is(err, orchestrator.ErrExtractionFailed), errors.Is(err, orchestrator.ErrResumeHandoffEmpty):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "extraction_failed",
			map[string]interface{}{"error_code": "extraction_failed"})
	case errors.Is(err, orchestrator.ErrContextResetFailed):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "context_reset_failed",
			map[string]interface{}{"error_code": "context_reset_failed"})
	default:
		h.logger.Error("resume with handoff failed", zap.String("session_id", sessionID), zap.Error(err))
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "failed to resume with handoff", nil)
	}
}

type taskHealthSession struct {
	SessionID      string                             `json:"session_id"`
	State          string                             `json:"state"`
	IsPrimary      bool                               `json:"is_primary"`
	AgentProfileID string                             `json:"agent_profile_id,omitempty"`
	LastActivityAt string                             `json:"last_activity_at,omitempty"`
	Cache          *orchestrator.SessionCacheEstimate `json:"cache,omitempty"`
	RecoveryBlocks []taskHealthRecoveryBlock          `json:"recovery_blocks,omitempty"`
	// RecoveryBlocksUnknown means the lookup failed, so an absent list proves nothing.
	RecoveryBlocksUnknown bool `json:"recovery_blocks_unknown,omitempty"`
}

type taskHealthPendingQuestion struct {
	PendingID     string `json:"pending_id"`
	SessionID     string `json:"session_id"`
	CreatedAt     string `json:"created_at"`
	AgeSeconds    int64  `json:"age_seconds"`
	QuestionCount int    `json:"question_count"`
}

type taskHealthResponse struct {
	TaskID                    string                           `json:"task_id"`
	State                     string                           `json:"state"`
	CurrentStepID             string                           `json:"current_step_id"`
	CurrentStep               string                           `json:"current_step,omitempty"`
	Sessions                  []taskHealthSession              `json:"sessions"`
	Gate                      map[string]interface{}           `json:"gate,omitempty"`
	PendingQuestions          []taskHealthPendingQuestion      `json:"pending_questions"`
	PendingQuestionCount      int                              `json:"pending_question_count"`
	PendingQuestionsTruncated bool                             `json:"pending_questions_truncated"`
	TransitionFailure         *service.TransitionFailureRecord `json:"transition_failure,omitempty"`
	OpenItems                 []conductReviewOpenItem          `json:"open_items"`
	ConductEvents             []*models.ConductEvent           `json:"conduct_events,omitempty"`
}

// handleGetTaskHealth reports one task's state, sessions, completion gate,
// pending questions, and last transition failure.
func (h *Handlers) handleGetTaskHealth(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	if h.taskSvc == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "task service is not configured", nil)
	}
	var req struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if strings.TrimSpace(req.TaskID) == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id is required", nil)
	}
	task, err := h.taskSvc.GetTask(ctx, req.TaskID)
	if err != nil || task == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "task not found", nil)
	}
	response := taskHealthResponse{
		TaskID:           task.ID,
		State:            string(task.State),
		CurrentStepID:    task.WorkflowStepID,
		Sessions:         []taskHealthSession{},
		PendingQuestions: []taskHealthPendingQuestion{},
	}
	if h.workflowCtrl != nil {
		if stepResp, stepErr := h.workflowCtrl.GetStep(ctx, task.WorkflowStepID); stepErr == nil && stepResp != nil && stepResp.Step != nil {
			response.CurrentStep = stepResp.Step.Name
		}
	}
	response.Sessions = h.taskHealthSessions(ctx, task.ID)
	response.Gate = h.taskHealthGate(ctx, task.ID)
	response.PendingQuestions, response.PendingQuestionCount, response.PendingQuestionsTruncated = h.taskHealthPendingQuestions(ctx, task)
	response.TransitionFailure, _ = h.taskSvc.GetTransitionFailure(ctx, task.ID)
	response.OpenItems = h.openBlockingReviewItems(ctx, task.ID)
	if response.OpenItems == nil {
		response.OpenItems = []conductReviewOpenItem{}
	}
	response.ConductEvents = h.conductEvents(ctx, task.ID, 50)
	return ws.NewResponse(msg.ID, msg.Action, response)
}

func (h *Handlers) taskHealthSessions(ctx context.Context, taskID string) []taskHealthSession {
	sessions, err := h.taskSvc.ListTaskSessions(ctx, taskID)
	if err != nil {
		h.logger.Warn("task health: failed to list sessions", zap.String("task_id", taskID), zap.Error(err))
		return []taskHealthSession{}
	}
	views := make([]taskHealthSession, 0, len(sessions))
	for _, session := range sessions {
		view := taskHealthSession{
			SessionID:      session.ID,
			State:          string(session.State),
			IsPrimary:      session.IsPrimary,
			AgentProfileID: session.AgentProfileID,
			LastActivityAt: session.UpdatedAt.UTC().Format(time.RFC3339),
		}
		if h.sessionHandoffResumer != nil {
			estimate := h.sessionHandoffResumer.SessionCacheEstimate(ctx, session.ID)
			view.Cache = &estimate
		}
		h.addRecoveryBlocks(ctx, session, &view)
		views = append(views, view)
	}
	return views
}

func (h *Handlers) taskHealthGate(ctx context.Context, taskID string) map[string]interface{} {
	gate, err := h.taskSvc.GetTaskCompletionGate(ctx, taskID)
	if err != nil || gate == nil {
		return nil
	}
	return map[string]interface{}{
		"blocked":             gate.Blocked,
		"revision":            gate.Revision,
		"blockers":            gateBlockersList(gate),
		"unverified_criteria": gateUnverifiedCriteriaList(gate),
	}
}

func (h *Handlers) taskHealthPendingQuestions(
	ctx context.Context,
	task *models.Task,
) ([]taskHealthPendingQuestion, int, bool) {
	if h.clarificationBundles == nil {
		return []taskHealthPendingQuestion{}, 0, false
	}
	// The task predicate is applied inside the bundle query, so another
	// task's bundles can never crowd this task's own bundles out of the page.
	opts := models.ListClarificationBundlesOptions{
		WorkspaceID: task.WorkspaceID,
		TaskID:      task.ID,
		Limit:       maxTaskHealthPendingQuestions,
	}
	if err := h.resolveBundleVisibility(ctx, &opts); err != nil {
		h.logger.Warn("task health: failed to resolve bundle visibility", zap.Error(err))
		return []taskHealthPendingQuestion{}, 0, false
	}
	page, err := h.clarificationBundles.ListUnresolvedClarificationBundles(ctx, opts)
	if err != nil || page == nil {
		h.logger.Warn("task health: failed to list pending questions", zap.String("task_id", task.ID), zap.Error(err))
		return []taskHealthPendingQuestion{}, 0, false
	}
	now := time.Now()
	views := make([]taskHealthPendingQuestion, 0, len(page.Bundles))
	for _, bundle := range page.Bundles {
		count := 0
		if messages, msgErr := h.clarificationBundles.FindMessagesByPendingID(ctx, bundle.PendingID); msgErr == nil {
			count = len(messages)
		}
		views = append(views, taskHealthPendingQuestion{
			PendingID:     bundle.PendingID,
			SessionID:     bundle.SessionID,
			CreatedAt:     bundle.CreatedAt.UTC().Format(time.RFC3339),
			AgeSeconds:    ageSecondsFloored(now, bundle.CreatedAt),
			QuestionCount: count,
		})
	}
	return views, len(views), page.HasMore
}

// handleGetAgentProfileUtilization reports remaining quota for a bounded set of
// agent profiles.
func (h *Handlers) handleGetAgentProfileUtilization(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		ProfileIDs []string `json:"profile_ids"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	ids, err := agentusage.NormalizeUtilizationProfileIDs(req.ProfileIDs)
	if err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, err.Error(), nil)
	}
	items := agentusage.CollectUtilization(ctx, h.profileUsageProvider, ids)
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{"profiles": items})
}
