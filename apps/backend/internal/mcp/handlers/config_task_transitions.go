package handlers

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
	"github.com/kandev/kandev/internal/task/transitionfailure"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	ws "github.com/kandev/kandev/pkg/websocket"
	"go.uber.org/zap"
)

const (
	// moveDispositionWouldApply marks a dry run whose move would commit now.
	moveDispositionWouldApply = "would_apply"
	// moveDispositionWouldDefer marks a dry run whose move would be recorded
	// for the source session's turn-end.
	moveDispositionWouldDefer = "would_defer"
	// moveDispositionNoOp marks a dry run that targets the task's current step.
	moveDispositionNoOp = "no_op"
)

// transitionsForStep builds the available-transition list for one step,
// resolving each destination step's name when the workflow controller is
// available. Shared by the blocked-move payload and list_task_transitions_kandev
// so both report the same transition vocabulary.
func (h *Handlers) transitionsForStep(ctx context.Context, step *wfmodels.WorkflowStep) []map[string]interface{} {
	transitions := make([]map[string]interface{}, 0, len(step.Events.Transitions))
	for _, tr := range step.Events.Transitions {
		entry := map[string]interface{}{
			"name":       tr.Name,
			"direction":  tr.Direction,
			"to_step_id": tr.ToStepID,
		}
		if h.workflowCtrl != nil && tr.ToStepID != "" {
			if resp, err := h.workflowCtrl.GetStep(ctx, tr.ToStepID); err == nil && resp != nil && resp.Step != nil {
				entry["to_step_name"] = resp.Step.Name
			}
		}
		transitions = append(transitions, entry)
	}
	return transitions
}

func gateBlockersList(gate *models.TaskCompletionGateSnapshot) []map[string]interface{} {
	blockers := make([]map[string]interface{}, 0, len(gate.Blockers))
	for _, b := range gate.Blockers {
		blockers = append(blockers, map[string]interface{}{
			"criterion_id": b.CriterionID,
			"reason":       b.Reason,
		})
	}
	return blockers
}

func gateUnverifiedCriteriaList(gate *models.TaskCompletionGateSnapshot) []map[string]interface{} {
	unverified := make([]map[string]interface{}, 0)
	for _, c := range gate.Criteria {
		if c.VerifiedRevision != c.CriterionRevision {
			unverified = append(unverified, map[string]interface{}{
				"id":                 c.ID,
				"description":        c.Description,
				"criterion_revision": c.CriterionRevision,
				"verified_revision":  c.VerifiedRevision,
			})
		}
	}
	return unverified
}

// taskTransitionsResponse is the list_task_transitions_kandev payload.
type taskTransitionsResponse struct {
	TaskID        string                   `json:"task_id"`
	CurrentStepID string                   `json:"current_step_id"`
	CurrentStep   string                   `json:"current_step,omitempty"`
	Transitions   []map[string]interface{} `json:"transitions"`
	Gate          map[string]interface{}   `json:"gate,omitempty"`
}

// handleListTaskTransitions reports the task's current step, its named
// transitions with destinations, and the current completion-gate snapshot.
func (h *Handlers) handleListTaskTransitions(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		TaskID string `json:"task_id"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if req.TaskID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id is required", nil)
	}
	if h.taskSvc == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "task service is not configured", nil)
	}
	task, err := h.taskSvc.GetTask(ctx, req.TaskID)
	if err != nil || task == nil {
		h.logger.Error("list_task_transitions: failed to load task",
			zap.String("task_id", req.TaskID), zap.Error(err))
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "failed to load task", nil)
	}
	response := taskTransitionsResponse{
		TaskID:        task.ID,
		CurrentStepID: task.WorkflowStepID,
		Transitions:   []map[string]interface{}{},
	}
	if h.workflowCtrl != nil {
		stepResp, stepErr := h.workflowCtrl.GetStep(ctx, task.WorkflowStepID)
		if stepErr == nil && stepResp != nil && stepResp.Step != nil {
			response.CurrentStep = stepResp.Step.Name
			response.Transitions = h.transitionsForStep(ctx, stepResp.Step)
		}
	}
	if gate, gateErr := h.taskSvc.GetTaskCompletionGate(ctx, task.ID); gateErr == nil && gate != nil {
		response.Gate = map[string]interface{}{
			"blocked":             gate.Blocked,
			"revision":            gate.Revision,
			"plan_stale":          gate.PlanStale,
			"blockers":            gateBlockersList(gate),
			"unverified_criteria": gateUnverifiedCriteriaList(gate),
		}
	}
	return ws.NewResponse(msg.ID, msg.Action, response)
}

// moveDryRunResponse reports what a move_task_kandev request would do without
// applying it. The completion-gate verdict is advisory: the authoritative guard
// runs inside the move transaction and cannot be evaluated read-only.
type moveDryRunResponse struct {
	DryRun               bool                     `json:"dry_run"`
	Disposition          string                   `json:"disposition"`
	TaskID               string                   `json:"task_id"`
	WorkflowID           string                   `json:"workflow_id"`
	WorkflowStepID       string                   `json:"workflow_step_id"`
	CurrentStepID        string                   `json:"current_step_id"`
	CurrentStep          string                   `json:"current_step,omitempty"`
	AvailableTransitions []map[string]interface{} `json:"available_transitions,omitempty"`
	GateAdvisory         map[string]interface{}   `json:"gate_advisory,omitempty"`
	// AlreadyApplied mirrors the real move's already_applied outcome for a
	// named transition that already landed on the task's current step.
	AlreadyApplied bool `json:"already_applied,omitempty"`
}

// dryRunMoveTask runs the same request validation, transition resolution,
// same-step detection, and source-session check as a real move, then reports
// the disposition without applying or deferring anything.
func (h *Handlers) dryRunMoveTask(ctx context.Context, msg *ws.Message, req moveTaskRequest) (*ws.Message, error) {
	if h.taskSvc == nil {
		return h.moveTaskFailure(ctx, msg, req.TaskID, ws.ErrorCodeInternalError, "task service is not configured", nil)
	}
	task, err := h.taskSvc.GetTask(ctx, req.TaskID)
	if err != nil || task == nil {
		h.logger.Error("move_task dry run: failed to load task",
			zap.String("task_id", req.TaskID), zap.Error(err))
		return h.moveTaskFailure(ctx, msg, req.TaskID, ws.ErrorCodeInternalError, "failed to load task for move validation", nil)
	}
	response := h.newMoveDryRunResponse(ctx, req, task)
	if task.WorkflowID == req.WorkflowID && task.WorkflowStepID == req.WorkflowStepID {
		return h.dryRunSameStep(ctx, msg, req, task, response)
	}
	return h.dryRunStepChange(ctx, msg, req, task, response)
}

func (h *Handlers) newMoveDryRunResponse(ctx context.Context, req moveTaskRequest, task *models.Task) moveDryRunResponse {
	response := moveDryRunResponse{
		DryRun:         true,
		TaskID:         req.TaskID,
		WorkflowID:     req.WorkflowID,
		WorkflowStepID: req.WorkflowStepID,
		CurrentStepID:  task.WorkflowStepID,
	}
	if h.workflowCtrl != nil {
		if stepResp, stepErr := h.workflowCtrl.GetStep(ctx, task.WorkflowStepID); stepErr == nil && stepResp != nil && stepResp.Step != nil {
			response.CurrentStep = stepResp.Step.Name
			response.AvailableTransitions = h.transitionsForStep(ctx, stepResp.Step)
		}
	}
	response.GateAdvisory = h.gateAdvisory(ctx, task.ID)
	return response
}

// dryRunSameStep runs the same authorization, archived, target, and
// position-only entry-option checks the real same-step path runs.
func (h *Handlers) dryRunSameStep(
	ctx context.Context,
	msg *ws.Message,
	req moveTaskRequest,
	task *models.Task,
	response moveDryRunResponse,
) (*ws.Message, error) {
	if code, message := h.validateSameStepMove(ctx, req, task); code != "" {
		return h.moveTaskFailure(ctx, msg, req.TaskID, code, message, nil)
	}
	response.Disposition = moveDispositionNoOp
	if req.Transition != "" {
		response.AlreadyApplied = true
	}
	return ws.NewResponse(msg.ID, msg.Action, response)
}

// dryRunStepChange validates a step change exactly as the real step-change
// path does before MoveTaskWithOptions would apply it, then reports whether the
// source session would apply it now or defer it to turn-end.
func (h *Handlers) dryRunStepChange(
	ctx context.Context,
	msg *ws.Message,
	req moveTaskRequest,
	task *models.Task,
	response moveDryRunResponse,
) (*ws.Message, error) {
	if code, message := h.validateMoveTargetAndScope(ctx, req, task, moveChange(task.WorkflowStepID, req.WorkflowStepID)); code != "" {
		return h.moveTaskFailure(ctx, msg, req.TaskID, code, message, nil)
	}
	disposition, failure, err := h.dryRunSessionDisposition(ctx, msg, req.TaskID)
	if failure != nil || err != nil {
		return failure, err
	}
	response.Disposition = disposition
	return ws.NewResponse(msg.ID, msg.Action, response)
}

func (h *Handlers) dryRunSessionDisposition(
	ctx context.Context,
	msg *ws.Message,
	taskID string,
) (string, *ws.Message, error) {
	session, lookupErr := h.lookupSession(ctx, taskID)
	if lookupErr != nil {
		if errors.Is(lookupErr, repoerrors.ErrTaskVersionConflict) {
			failure, err := h.moveTaskFailure(ctx, msg, taskID, ws.ErrorCodeConflict,
				"task has multiple active sessions",
				transitionfailure.Rule(transitionfailure.RuleActiveSession, "task has multiple active sessions"))
			return "", failure, err
		}
		h.logger.Error("move_task dry run: failed to list task sessions",
			zap.String("task_id", taskID), zap.Error(lookupErr))
		failure, err := h.moveTaskFailure(ctx, msg, taskID, ws.ErrorCodeInternalError, "failed to list task sessions", nil)
		return "", failure, err
	}
	if session != nil && (session.State == models.TaskSessionStateRunning || session.State == models.TaskSessionStateStarting) {
		return moveDispositionWouldDefer, nil, nil
	}
	return moveDispositionWouldApply, nil, nil
}

// gateAdvisory returns the current completion-gate snapshot marked advisory.
// It is not the repository guard's verdict; the guard runs inside the move
// transaction and may refuse a move this snapshot does not flag.
func (h *Handlers) gateAdvisory(ctx context.Context, taskID string) map[string]interface{} {
	if h.taskSvc == nil {
		return nil
	}
	gate, err := h.taskSvc.GetTaskCompletionGate(ctx, taskID)
	if err != nil || gate == nil {
		return nil
	}
	return map[string]interface{}{
		"advisory":            true,
		"blocked":             gate.Blocked,
		"revision":            gate.Revision,
		"plan_stale":          gate.PlanStale,
		"blockers":            gateBlockersList(gate),
		"unverified_criteria": gateUnverifiedCriteriaList(gate),
		"note":                "Advisory only: the authoritative completion guard runs inside the move transaction and can refuse a move this snapshot does not flag.",
	}
}
