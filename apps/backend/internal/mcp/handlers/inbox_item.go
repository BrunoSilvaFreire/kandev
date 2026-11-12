package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/task/models"
	ws "github.com/kandev/kandev/pkg/websocket"
	"go.uber.org/zap"
)

const (
	inboxActionDismiss = "dismiss"
	inboxActionSnooze  = "snooze"
	inboxActionRestore = "restore"
)

// InboxItemStore is the per-user dismiss/snooze sidecar shared with the
// Needs-you Inbox HTTP handlers.
type InboxItemStore interface {
	UpsertClarificationInboxSidecar(ctx context.Context, userID, pendingID string, state models.ClarificationSidecarState, snoozeUntil *time.Time, now time.Time) error
	DeleteClarificationInboxSidecar(ctx context.Context, userID, pendingID string) error
}

// SetInboxItemStore wires the per-user inbox sidecar store.
func (h *Handlers) SetInboxItemStore(store InboxItemStore) {
	h.inboxItemStore = store
}

func (h *Handlers) registerInboxItemHandlers(d *guardedMCPDispatcher) {
	d.RegisterFunc(ws.ActionMCPManageInboxItem, h.handleManageInboxItem)
}

type manageInboxItemRequest struct {
	PendingID      string `json:"pending_id"`
	Action         string `json:"action"`
	SnoozeDuration string `json:"snooze_duration"`
}

// handleManageInboxItem dismisses, snoozes, or restores one inbox bundle for the
// caller's user scope. It uses the same authorization, store calls, user id,
// and duration parsing as the HTTP sidecar endpoints.
func (h *Handlers) handleManageInboxItem(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req manageInboxItemRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	pendingID := strings.TrimSpace(req.PendingID)
	if pendingID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "pending_id is required", nil)
	}
	action := strings.TrimSpace(req.Action)
	switch action {
	case inboxActionDismiss, inboxActionSnooze, inboxActionRestore:
	default:
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "action must be dismiss, snooze, or restore", nil)
	}
	var snoozeDuration time.Duration
	if action == inboxActionSnooze {
		duration, err := clarification.ParseInboxSnoozeDuration(req.SnoozeDuration)
		if err != nil {
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, err.Error(), nil)
		}
		snoozeDuration = duration
	}
	if h.clarificationResolver == nil || h.inboxItemStore == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "inbox item management is unavailable", nil)
	}
	if _, _, err := h.clarificationResolver.AuthorizeBundleAccess(ctx, pendingID); err != nil {
		if errors.Is(err, clarification.ErrBundleNotFound) {
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "inbox item not found", nil)
		}
		h.logger.Error("manage_inbox_item: failed to authorize bundle access",
			zap.String("pending_id", pendingID), zap.Error(err))
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "failed to update needs-you inbox", nil)
	}
	now := time.Now().UTC()
	userID := clarification.InboxUserID(ctx)
	var storeErr error
	switch action {
	case inboxActionDismiss:
		storeErr = h.inboxItemStore.UpsertClarificationInboxSidecar(ctx, userID, pendingID, models.ClarificationSidecarDismissed, nil, now)
	case inboxActionSnooze:
		until := now.Add(snoozeDuration)
		storeErr = h.inboxItemStore.UpsertClarificationInboxSidecar(ctx, userID, pendingID, models.ClarificationSidecarSnoozed, &until, now)
	case inboxActionRestore:
		storeErr = h.inboxItemStore.DeleteClarificationInboxSidecar(ctx, userID, pendingID)
	}
	if storeErr != nil {
		h.logger.Error("manage_inbox_item: failed to update sidecar",
			zap.String("pending_id", pendingID), zap.String("action", action), zap.Error(storeErr))
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "failed to update needs-you inbox", nil)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{
		"success": true, "pending_id": pendingID, "action": action,
	})
}
