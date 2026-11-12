package handlers

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/kandev/kandev/internal/task/models"
	ws "github.com/kandev/kandev/pkg/websocket"
)

type cancelStepWorkerRequest struct {
	TaskID          string `json:"task_id"`
	WorkerSessionID string `json:"worker_session_id"`
	SenderTaskID    string `json:"sender_task_id"`
	SenderSessionID string `json:"sender_session_id"`
}

func (h *Handlers) handleCancelStepWorker(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req cancelStepWorkerRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if req.TaskID == "" || req.WorkerSessionID == "" || req.SenderSessionID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id, worker_session_id, and sender_session_id are required", nil)
	}
	visitID, authErr := h.authorizeStepWorkerCancellation(ctx, req)
	if authErr != nil {
		return ws.NewError(msg.ID, msg.Action, authErr.code, authErr.message, nil)
	}
	worker, err := h.sessionRepo.GetTaskSession(ctx, req.WorkerSessionID)
	if err != nil || worker == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "worker session not found on this task", nil)
	}
	if isTerminalWorkerState(worker.State) {
		return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{
			"status": "already_terminal", "task_id": req.TaskID, "session_id": worker.ID, "state": worker.State,
		})
	}
	if err := h.recheckStepWorkerCancellation(ctx, req, visitID); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeConflict, err.Error(), nil)
	}
	if err := h.workerSessionStopper.StopSession(ctx, worker.ID, "workflow coordinator cancelled worker", false); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, fmt.Sprintf("failed to cancel worker session: %v", err), nil)
	}
	worker, err = h.sessionRepo.GetTaskSession(ctx, worker.ID)
	if err != nil || worker == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "worker cancellation was requested but its terminal state could not be read", nil)
	}
	if !isTerminalWorkerState(worker.State) {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeConflict, fmt.Sprintf("worker stop was requested but session remains in state %q", worker.State), nil)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{
		"status": "stopped", "task_id": req.TaskID, "session_id": worker.ID, "state": worker.State,
	})
}

type cancelStepWorkerError struct {
	code    string
	message string
}

func (e *cancelStepWorkerError) Error() string { return e.message }

func (h *Handlers) authorizeStepWorkerCancellation(ctx context.Context, req cancelStepWorkerRequest) (string, *cancelStepWorkerError) {
	if req.SenderTaskID != req.TaskID || req.WorkerSessionID == req.SenderSessionID {
		return "", &cancelStepWorkerError{ws.ErrorCodeForbidden, "only the same-task coordinator may cancel a sibling worker"}
	}
	if h.workerSessionStopper == nil {
		return "", &cancelStepWorkerError{ws.ErrorCodeInternalError, "worker session cancellation is unavailable"}
	}
	reader, ok := h.sessionRepo.(stepVisitCoordinatorReader)
	if !ok || h.taskSvc == nil {
		return "", &cancelStepWorkerError{ws.ErrorCodeInternalError, "step visit authority is unavailable"}
	}
	task, err := h.taskSvc.GetTask(ctx, req.TaskID)
	if err != nil || task == nil || task.WorkflowStepID == "" {
		return "", &cancelStepWorkerError{ws.ErrorCodeInternalError, "failed to resolve current workflow step"}
	}
	visitID, coordinatorID, err := reader.GetStepVisitCoordinator(ctx, req.TaskID, task.WorkflowStepID)
	if err != nil {
		return "", &cancelStepWorkerError{ws.ErrorCodeInternalError, "failed to resolve current step visit"}
	}
	if coordinatorID == "" || coordinatorID != req.SenderSessionID {
		return "", &cancelStepWorkerError{ws.ErrorCodeForbidden, "caller is not the current step coordinator"}
	}
	if authErr := h.authorizeSpawnedStepWorker(ctx, req, visitID); authErr != nil {
		return "", authErr
	}
	return visitID, nil
}

func (h *Handlers) authorizeSpawnedStepWorker(ctx context.Context, req cancelStepWorkerRequest, visitID string) *cancelStepWorkerError {
	worker, err := h.sessionRepo.GetTaskSession(ctx, req.WorkerSessionID)
	if err != nil || worker == nil || worker.TaskID != req.TaskID {
		return &cancelStepWorkerError{ws.ErrorCodeNotFound, "worker session not found on this task"}
	}
	if worker.AssociatedStepVisitID != visitID || spawnedBySession(worker.Metadata) != req.SenderSessionID || spawnedFromTask(worker.Metadata) != req.TaskID {
		return &cancelStepWorkerError{ws.ErrorCodeForbidden, "session is not a worker spawned by this coordinator in the current step visit"}
	}
	return nil
}

func (h *Handlers) recheckStepWorkerCancellation(ctx context.Context, req cancelStepWorkerRequest, expectedVisitID string) error {
	reader := h.sessionRepo.(stepVisitCoordinatorReader)
	task, err := h.taskSvc.GetTask(ctx, req.TaskID)
	if err != nil || task == nil {
		return fmt.Errorf("workflow step changed before worker cancellation")
	}
	visitID, coordinatorID, err := reader.GetStepVisitCoordinator(ctx, req.TaskID, task.WorkflowStepID)
	if err != nil || visitID != expectedVisitID || coordinatorID != req.SenderSessionID {
		return fmt.Errorf("workflow step changed before worker cancellation")
	}
	worker, err := h.sessionRepo.GetTaskSession(ctx, req.WorkerSessionID)
	if err != nil || worker == nil || worker.TaskID != req.TaskID || worker.AssociatedStepVisitID != visitID {
		return fmt.Errorf("worker session left the current step visit before cancellation")
	}
	return nil
}

func spawnedBySession(metadata map[string]interface{}) string {
	origin, _ := metadata[models.SessionMetaKeySpawnOrigin].(map[string]interface{})
	return models.StringFromAny(origin["session_id"])
}

func spawnedFromTask(metadata map[string]interface{}) string {
	origin, _ := metadata[models.SessionMetaKeySpawnOrigin].(map[string]interface{})
	return models.StringFromAny(origin["task_id"])
}

func isTerminalWorkerState(state models.TaskSessionState) bool {
	return state == models.TaskSessionStateCompleted || state == models.TaskSessionStateFailed || state == models.TaskSessionStateCancelled
}
