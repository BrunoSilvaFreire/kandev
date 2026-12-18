// @doc-scout owner="mcp/handlers" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
//
// Shared conduct-guardrail helpers. The refusal is always the answer the
// caller sees; recording it is a best-effort append that never changes the
// outcome, so a ledger write failure cannot turn a denial into a success.
package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"go.uber.org/zap"

	"github.com/kandev/kandev/internal/agentctl/types/streams"
	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/common/securityutil"
	mcporigin "github.com/kandev/kandev/internal/mcp/origin"
	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
	"github.com/kandev/kandev/internal/task/repository/sqlite"
	"github.com/kandev/kandev/internal/task/service"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// conductRepo returns the append-only ledger when the wired task repository
// implements it.
func (h *Handlers) conductRepo() repository.ConductRepository {
	if h.taskRepo == nil {
		return nil
	}
	repo, _ := h.taskRepo.(repository.ConductRepository)
	return repo
}

// recordConduct appends one refusal or waiver record using the authenticated
// caller identity when available rather than trusting raw payload fields alone.
func (h *Handlers) recordConduct(
	ctx context.Context,
	taskID, sessionID string,
	rule models.ConductRule,
	kind models.ConductEventKind,
	detail string,
) {
	repo := h.conductRepo()
	if repo == nil || taskID == "" {
		return
	}
	resolvedSessionID, actor := resolvedConductActor(ctx, sessionID)
	event := &models.ConductEvent{
		TaskID:    taskID,
		SessionID: resolvedSessionID,
		Rule:      rule,
		Kind:      kind,
		Actor:     actor,
		Detail:    detail,
	}
	if err := repo.AppendConductEvent(ctx, event); err != nil && h.logger != nil {
		h.logger.Warn("failed to record conduct event",
			zap.String("task_id", taskID),
			zap.String("kind", string(kind)),
			zap.Error(err))
	}
}

func resolvedConductActor(ctx context.Context, sessionID string) (resolvedSessionID, actor string) {
	resolvedSessionID = strings.TrimSpace(sessionID)
	if principal, ok := mcpscope.PrincipalFromContext(ctx); ok {
		if resolvedSessionID == "" && strings.TrimSpace(principal.CallerSessionID) != "" {
			resolvedSessionID = strings.TrimSpace(principal.CallerSessionID)
		}
		if id := strings.TrimSpace(principal.CallerSessionID); id != "" {
			return resolvedSessionID, id
		}
		if id := strings.TrimSpace(principal.AutomationID); id != "" {
			return resolvedSessionID, id
		}
		if id := strings.TrimSpace(principal.CoordinatorID); id != "" {
			return resolvedSessionID, id
		}
	}
	if identity, ok := authn.IdentityFromContext(ctx); ok {
		if id := strings.TrimSpace(identity.UserID); id != "" {
			return resolvedSessionID, id
		}
	}
	if resolvedSessionID != "" {
		return resolvedSessionID, resolvedSessionID
	}
	return "", "mcp"
}

// conductReviewOpenItem is the health projection of one blocking finding.
type conductReviewOpenItem = models.TaskReviewOpenItem

// blockingReviewItem reports whether a finding blocks completion. A blocker or
// major finding always blocks; a TODO category blocks regardless of severity.
func blockingReviewItem(finding *models.TaskReviewFinding) bool {
	return models.BlockingReviewItem(finding)
}

// openBlockingReviewItems returns the current blocking findings for a task.
func (h *Handlers) openBlockingReviewItems(ctx context.Context, taskID string) []conductReviewOpenItem {
	if h.reviewService == nil || taskID == "" {
		return nil
	}
	review, err := h.reviewService.GetTaskReview(ctx, taskID)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("conduct gate: failed to read review findings",
				zap.String("task_id", taskID), zap.Error(err))
		}
		// Fail closed: an unreadable review cannot prove there is no blocker.
		return []conductReviewOpenItem{{
			FindingID: "review_unavailable",
			Severity:  string(models.ReviewSeverityBlocker),
			Title:     "task review findings could not be read",
		}}
	}
	items := make([]conductReviewOpenItem, 0, len(review.Findings))
	for _, finding := range review.Findings {
		if !blockingReviewItem(finding) {
			continue
		}
		items = append(items, conductReviewOpenItem{
			FindingID: finding.ID,
			Severity:  string(finding.Severity),
			Title:     finding.Title,
			FilePath:  finding.FilePath,
			Category:  finding.Category,
			RunID:     finding.RunID,
		})
	}
	return items
}

// conductEvents returns the newest bounded ledger entries for health.
func (h *Handlers) conductEvents(ctx context.Context, taskID string, limit int) []*models.ConductEvent {
	repo := h.conductRepo()
	if repo == nil || taskID == "" {
		return nil
	}
	events, err := repo.ListConductEvents(ctx, taskID, limit)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("task health: failed to read conduct events",
				zap.String("task_id", taskID), zap.Error(err))
		}
		return nil
	}
	return events
}

// registerConductHandlers registers A5 hook-bypass actions. The internal
// agentctl check registers directly on dispatcher (gated by IsTrustedInternalCall)
// so automation and coordinator agents remain covered without opening an MCP tool.
func (h *Handlers) registerConductHandlers(dispatcher *ws.Dispatcher, d *guardedMCPDispatcher) {
	if dispatcher != nil {
		dispatcher.RegisterFunc(ws.ActionMCPCheckGitHookBypass, h.handleCheckGitHookBypass)
	}
	if d != nil {
		d.RegisterFunc(ws.ActionMCPWriteGitHookBypassWaiver, h.handleWriteGitHookBypassWaiver)
	}
}

type checkGitHookBypassRequest struct {
	TaskID     string `json:"task_id"`
	SessionID  string `json:"session_id"`
	ToolCallID string `json:"tool_call_id"`
	Flag       string `json:"flag"`
	Command    string `json:"command"`
}

func (h *Handlers) handleCheckGitHookBypass(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	if !mcporigin.IsTrustedInternalCall(ctx) {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeUnknownAction, "Unknown action", nil)
	}
	var req checkGitHookBypassRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	taskID := strings.TrimSpace(req.TaskID)
	sessionID := strings.TrimSpace(req.SessionID)
	if principal, ok := mcpscope.PrincipalFromContext(ctx); ok {
		if principal.CallerTaskID != "" {
			taskID = principal.CallerTaskID
		}
		if principal.CallerSessionID != "" {
			sessionID = principal.CallerSessionID
		}
	}
	flag := strings.TrimSpace(req.Flag)
	command := strings.TrimSpace(req.Command)
	if taskID == "" || flag == "" || command == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id, flag, and command are required", nil)
	}
	denial := &streams.PermissionDenial{
		Code: streams.PermissionDenialCodeGitHookBypassDenied,
		Flag: flag,
	}
	repo := h.conductRepo()
	if repo == nil {
		return ws.NewResponse(msg.ID, msg.Action, map[string]any{
			"allowed": false,
			"denial":  denial,
		})
	}
	actor := sessionID
	if actor == "" {
		actor = "agentctl"
	}
	detail := flag + ": " + command
	waiver, consumed, err := repo.ConsumeGitHookBypassWaiver(ctx, taskID, sessionID, flag, command, actor, req.ToolCallID, detail)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("git hook bypass waiver check failed; failing closed",
				zap.String("task_id", taskID),
				zap.String("flag", flag),
				zap.Error(err))
		}
		return ws.NewResponse(msg.ID, msg.Action, map[string]any{
			"allowed": false,
			"denial":  denial,
		})
	}
	if consumed && waiver != nil {
		return ws.NewResponse(msg.ID, msg.Action, map[string]any{
			"allowed":   true,
			"waiver_id": waiver.ID,
		})
	}
	eventID := sqlite.HookBypassConductEventID(sessionID, req.ToolCallID)
	if _, recErr := repo.AppendConductEventIfAbsent(ctx, &models.ConductEvent{
		ID:        eventID,
		TaskID:    taskID,
		SessionID: sessionID,
		Rule:      models.ConductRuleHookBypass,
		Kind:      models.ConductKindGitHookBypassDenied,
		Actor:     actor,
		Detail:    detail,
	}); recErr != nil && h.logger != nil {
		h.logger.Warn("failed to record git hook bypass denial",
			zap.String("task_id", taskID),
			zap.String("flag", flag),
			zap.Error(recErr))
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]any{
		"allowed": false,
		"denial":  denial,
	})
}

type writeGitHookBypassWaiverRequest struct {
	TaskID    string `json:"task_id"`
	SessionID string `json:"session_id,omitempty"`
	Flag      string `json:"flag"`
	Command   string `json:"command"`
	Reason    string `json:"reason"`
}

func (h *Handlers) handleWriteGitHookBypassWaiver(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	if _, hasPrincipal := mcpscope.PrincipalFromContext(ctx); hasPrincipal || !mcporigin.IsTrustedExternalTransport(ctx) {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeForbidden, "git hook bypass waivers may only be recorded by a human on the external surface", nil)
	}
	identity, ok := authn.IdentityFromContext(ctx)
	if !ok || strings.TrimSpace(identity.UserID) == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeForbidden, "git hook bypass waivers require an authenticated human owner", nil)
	}
	var req writeGitHookBypassWaiverRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	req.TaskID = strings.TrimSpace(req.TaskID)
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.Flag = strings.TrimSpace(req.Flag)
	req.Command = strings.TrimSpace(req.Command)
	req.Reason = strings.TrimSpace(req.Reason)
	if req.TaskID == "" || req.Command == "" || req.Reason == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id, command, and reason are required", nil)
	}
	if req.Flag != securityutil.GitHookBypassFlagNoVerify && req.Flag != securityutil.GitHookBypassFlagNoGPGSign {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "flag must be --no-verify or --no-gpg-sign", nil)
	}
	if h.taskSvc != nil {
		if _, err := h.taskSvc.GetTask(ctx, req.TaskID); err != nil {
			if errors.Is(err, repoerrors.ErrTaskNotFound) {
				return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "task not found", nil)
			}
			if service.IsForbidden(err) {
				return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeForbidden, "forbidden", nil)
			}
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "failed to load task", nil)
		}
	}
	repo := h.conductRepo()
	if repo == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "conduct repository is unavailable", nil)
	}
	waiver := &models.GitHookBypassWaiver{
		TaskID:     req.TaskID,
		SessionID:  req.SessionID,
		Flag:       req.Flag,
		Command:    req.Command,
		Reason:     req.Reason,
		ApprovedBy: identity.UserID,
	}
	if err := repo.CreateGitHookBypassWaiver(ctx, waiver); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "failed to record git hook bypass waiver", nil)
	}
	return ws.NewResponse(msg.ID, msg.Action, waiver)
}
