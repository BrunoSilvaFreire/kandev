package handlers

import (
	"context"
	"encoding/json"
	"strings"

	workflowmove "github.com/kandev/kandev/internal/workflow/move"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// maxBulkTaskOperations bounds one bulk_task_operation_kandev call.
const maxBulkTaskOperations = 50

const (
	bulkOperationMove    = "move"
	bulkOperationArchive = "archive"
)

// bulkTaskOperationRequest is the parsed bulk_task_operation_kandev payload.
// The move target fields mirror move_task_kandev and are forwarded unchanged to
// the single-task handler for every task.
type bulkTaskOperationRequest struct {
	Operation       string                     `json:"operation"`
	TaskIDs         []string                   `json:"task_ids"`
	WorkflowID      string                     `json:"workflow_id"`
	WorkflowStepID  string                     `json:"workflow_step_id"`
	Transition      string                     `json:"transition"`
	Position        int                        `json:"position"`
	Prompt          string                     `json:"prompt"`
	EntryOptions    *workflowmove.EntryOptions `json:"entry_options,omitempty"`
	SenderSessionID string                     `json:"sender_session_id"`
	SenderTaskID    string                     `json:"sender_task_id"`
	CallerTaskID    string                     `json:"caller_task_id"`
	DryRun          bool                       `json:"dry_run"`
}

type bulkTaskOperationResult struct {
	TaskID string          `json:"task_id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

type bulkTaskOperationResponse struct {
	Operation string                    `json:"operation"`
	DryRun    bool                      `json:"dry_run"`
	Total     int                       `json:"total"`
	Succeeded int                       `json:"succeeded"`
	Failed    int                       `json:"failed"`
	Results   []bulkTaskOperationResult `json:"results"`
}

// handleBulkTaskOperation applies one move or archive to each task in order and
// returns one result per task. It is not atomic: a task's failure does not stop
// the others. Each task goes through the same single-task handler as a direct
// call, so authorization, the completion gate, deferral, and step-telemetry
// attribution apply per task unchanged.
func (h *Handlers) handleBulkTaskOperation(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req bulkTaskOperationRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	operation := strings.TrimSpace(req.Operation)
	if operation != bulkOperationMove && operation != bulkOperationArchive {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "operation must be move or archive", nil)
	}
	if len(req.TaskIDs) == 0 {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_ids must contain at least one task", nil)
	}
	if len(req.TaskIDs) > maxBulkTaskOperations {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_ids must contain at most 50 tasks", nil)
	}
	seen := make(map[string]struct{}, len(req.TaskIDs))
	for _, taskID := range req.TaskIDs {
		if strings.TrimSpace(taskID) == "" {
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_ids must not contain an empty id", nil)
		}
		if _, duplicate := seen[taskID]; duplicate {
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_ids must not contain duplicates", nil)
		}
		seen[taskID] = struct{}{}
	}

	response := bulkTaskOperationResponse{
		Operation: operation,
		DryRun:    req.DryRun,
		Total:     len(req.TaskIDs),
		Results:   make([]bulkTaskOperationResult, 0, len(req.TaskIDs)),
	}
	for _, taskID := range req.TaskIDs {
		entry := h.applyBulkTaskOperation(ctx, msg, req, operation, taskID)
		if entry.OK {
			response.Succeeded++
		} else {
			response.Failed++
		}
		response.Results = append(response.Results, entry)
	}
	return ws.NewResponse(msg.ID, msg.Action, response)
}

// applyBulkTaskOperation runs one task through the matching single-task handler
// and packages its response or error envelope for the bulk result list.
func (h *Handlers) applyBulkTaskOperation(
	ctx context.Context,
	msg *ws.Message,
	req bulkTaskOperationRequest,
	operation, taskID string,
) bulkTaskOperationResult {
	entry := bulkTaskOperationResult{TaskID: taskID}
	payload, err := json.Marshal(bulkTaskPayload(req, operation, taskID))
	if err != nil {
		entry.Error = marshalBulkError("failed to encode task payload")
		return entry
	}
	subMessage := &ws.Message{ID: msg.ID, Action: msg.Action, Payload: payload}
	var response *ws.Message
	if operation == bulkOperationMove {
		response, err = h.handleMoveTask(ctx, subMessage)
	} else {
		response, err = h.handleArchiveTask(ctx, subMessage)
	}
	switch {
	case err != nil:
		entry.Error = marshalBulkError(err.Error())
	case response == nil:
		entry.Error = marshalBulkError("task operation returned no response")
	case response.Type == ws.MessageTypeError:
		entry.Error = response.Payload
	default:
		entry.OK = true
		entry.Result = response.Payload
	}
	return entry
}

// bulkTaskPayload builds the per-task payload forwarded to the single-task
// handler, preserving the server-injected sender and caller attribution.
func bulkTaskPayload(req bulkTaskOperationRequest, operation, taskID string) map[string]interface{} {
	payload := map[string]interface{}{"task_id": taskID}
	if req.SenderTaskID != "" {
		payload["sender_task_id"] = req.SenderTaskID
	}
	if req.SenderSessionID != "" {
		payload["sender_session_id"] = req.SenderSessionID
	}
	if req.CallerTaskID != "" {
		payload["caller_task_id"] = req.CallerTaskID
	}
	if operation != bulkOperationMove {
		return payload
	}
	if req.WorkflowID != "" {
		payload["workflow_id"] = req.WorkflowID
	}
	if req.WorkflowStepID != "" {
		payload["workflow_step_id"] = req.WorkflowStepID
	}
	if req.Transition != "" {
		payload["transition"] = req.Transition
	}
	if req.Prompt != "" {
		payload["prompt"] = req.Prompt
	}
	if req.EntryOptions != nil {
		payload["entry_options"] = req.EntryOptions
	}
	payload["position"] = req.Position
	if req.DryRun {
		payload["dry_run"] = true
	}
	return payload
}

func marshalBulkError(message string) json.RawMessage {
	encoded, _ := json.Marshal(map[string]string{"message": message})
	return encoded
}
