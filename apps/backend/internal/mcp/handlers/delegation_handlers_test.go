package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/delegation"
	delegationsvc "github.com/kandev/kandev/internal/delegation/service"
	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	taskmodels "github.com/kandev/kandev/internal/task/models"
	ws "github.com/kandev/kandev/pkg/websocket"
)

type fakeDelegationService struct {
	grantRequest  delegationsvc.CreateGrantRequest
	answerRequest delegationsvc.AnswerApprovalRequest
	reverseReason string
	err           error
}

func (f *fakeDelegationService) CreateGrant(_ context.Context, request delegationsvc.CreateGrantRequest) (*delegation.Grant, error) {
	f.grantRequest = request
	if f.err != nil {
		return nil, f.err
	}
	return &delegation.Grant{
		ID: "grant-1", DelegatorUserID: "user-1", DelegatorKind: delegation.DelegatorKindUser,
		WorkspaceID: request.WorkspaceID, DelegateProfileID: request.DelegateProfileID,
		Subjects: request.Subjects, Mode: request.Mode, Policy: delegation.Policy{}, PolicyVersion: "sha256:x",
		ExpiresAt: request.ExpiresAt, CreatedAt: request.ExpiresAt.Add(-1),
	}, nil
}

func (f *fakeDelegationService) RevokeGrant(context.Context, string) (*delegation.Grant, error) {
	return nil, f.err
}

func (f *fakeDelegationService) ListGrants(context.Context, string) ([]*delegation.Grant, error) {
	return nil, f.err
}

func (f *fakeDelegationService) GetGrant(context.Context, string) (*delegation.Grant, []*delegation.ReversedDecision, error) {
	return nil, nil, f.err
}

func (f *fakeDelegationService) ListDecisions(context.Context, delegation.DecisionFilter) ([]*delegation.ReversedDecision, error) {
	return nil, f.err
}

func (f *fakeDelegationService) ReverseDecision(_ context.Context, _, reason string) (bool, error) {
	f.reverseReason = reason
	return true, f.err
}

func (f *fakeDelegationService) ListMyGrants(context.Context) ([]*delegation.Grant, error) {
	return nil, f.err
}

func (f *fakeDelegationService) AnswerApproval(_ context.Context, request delegationsvc.AnswerApprovalRequest) (*delegationsvc.AnswerApprovalResult, error) {
	f.answerRequest = request
	if f.err != nil {
		return nil, f.err
	}
	return &delegationsvc.AnswerApprovalResult{
		Claimed: true, Decision: request.Decision, Outcome: delegation.OutcomeApplied,
		Attribution: &delegationsvc.AnswerAttribution{
			ActorKind: "delegate", DelegationID: "grant-1", DecisionID: "dec-1", DelegatorUserID: "user-1",
		},
	}, nil
}

func delegationMessage(t *testing.T, action string, payload map[string]interface{}) *ws.Message {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return &ws.Message{ID: "req-1", Action: action, Payload: encoded}
}

func TestHandleGrantDelegationMapsRequest(t *testing.T) {
	svc := &fakeDelegationService{}
	h := &Handlers{delegationSvc: svc}
	msg := delegationMessage(t, ws.ActionMCPGrantDelegation, map[string]interface{}{
		"workspace_id": "ws-1", "delegate_profile_id": "prof-1", "delegate_task_id": "task-1",
		"subjects": []string{"task_plan"}, "mode": "active", "expires_at": "2026-12-16T00:00:00Z",
	})
	response, err := h.handleGrantDelegation(context.Background(), msg)
	if err != nil || response.Type != ws.MessageTypeResponse {
		t.Fatalf("grant response = %+v err=%v", response, err)
	}
	if svc.grantRequest.WorkspaceID != "ws-1" || svc.grantRequest.DelegateTaskID != "task-1" ||
		svc.grantRequest.Mode != "active" || len(svc.grantRequest.Subjects) != 1 {
		t.Fatalf("grant request = %+v", svc.grantRequest)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(response.Payload, &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["status"] != delegation.StatusActive || payload["grant_id"] != "grant-1" {
		t.Fatalf("grant view = %+v", payload)
	}
}

func TestHandleGrantDelegationRefusesSuppliedDelegator(t *testing.T) {
	svc := &fakeDelegationService{}
	h := &Handlers{delegationSvc: svc}
	msg := delegationMessage(t, ws.ActionMCPGrantDelegation, map[string]interface{}{
		"workspace_id": "ws-1", "delegate_profile_id": "prof-1", "subjects": []string{"task_plan"},
		"mode": "active", "expires_at": "2026-12-16T00:00:00Z", "delegator_user_id": "someone-else",
	})
	response, err := h.handleGrantDelegation(context.Background(), msg)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	assertWSErrorCode(t, response, delegation.CodeGrantRequiresHuman)
	if svc.grantRequest.WorkspaceID != "" {
		t.Fatal("refused grant still reached the service")
	}
}

func TestHandleAnswerApprovalAsDelegateMapsRequestAndCodes(t *testing.T) {
	svc := &fakeDelegationService{}
	h := &Handlers{delegationSvc: svc}
	msg := delegationMessage(t, ws.ActionMCPAnswerApprovalAsDelegate, map[string]interface{}{
		"pending_id": "pending-1", "decision": "revise", "reason": "The plan is missing a rollback step.",
		"feedback": "Please add one.",
	})
	response, err := h.handleAnswerApprovalAsDelegate(context.Background(), msg)
	if err != nil || response.Type != ws.MessageTypeResponse {
		t.Fatalf("answer response = %+v err=%v", response, err)
	}
	if svc.answerRequest.PendingID != "pending-1" || svc.answerRequest.Decision != "revise" ||
		svc.answerRequest.Feedback != "Please add one." {
		t.Fatalf("answer request = %+v", svc.answerRequest)
	}

	svc.err = delegation.NewRefusal(delegation.CodeSelfApprovalRefused, "the delegate may not decide an artifact it produced")
	response, err = h.handleAnswerApprovalAsDelegate(context.Background(), msg)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	assertWSErrorCode(t, response, delegation.CodeSelfApprovalRefused)
}

func assertWSErrorCode(t *testing.T, response *ws.Message, code string) {
	t.Helper()
	if response == nil || response.Type != ws.MessageTypeError {
		t.Fatalf("response = %+v, want an error", response)
	}
	var payload ws.ErrorPayload
	if err := json.Unmarshal(response.Payload, &payload); err != nil {
		t.Fatalf("decode error payload: %v", err)
	}
	if payload.Code != code {
		t.Fatalf("error code = %q, want %q", payload.Code, code)
	}
}

type fakeBundleLister struct {
	messages []*taskmodels.Message
	err      error
}

func (f *fakeBundleLister) ListUnresolvedClarificationBundles(
	context.Context, taskmodels.ListClarificationBundlesOptions,
) (*taskmodels.ClarificationBundlePage, error) {
	return &taskmodels.ClarificationBundlePage{}, nil
}

func (f *fakeBundleLister) FindMessagesByPendingID(context.Context, string) ([]*taskmodels.Message, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.messages, nil
}

func TestAgentPrincipalCannotAnswerApprovalBundleThroughGenericPath(t *testing.T) {
	lister := &fakeBundleLister{messages: []*taskmodels.Message{{
		ID: "message-1", TaskID: "task-1", TaskSessionID: "session-producer",
		Metadata: map[string]interface{}{
			"pending_id": "pending-1",
			"approval":   map[string]interface{}{"subject": "task_plan"},
		},
	}}}
	h := &Handlers{clarificationBundles: lister, logger: logger.Default()}
	ctx := mcpscope.WithPrincipal(context.Background(), mcpscope.Principal{
		CallerTaskID: "task-delegate", CallerSessionID: "session-delegate", Surface: "kanban-task",
	})
	msg := delegationMessage(t, ws.ActionMCPAnswerQuestion, map[string]interface{}{
		"pending_id": "pending-1",
		"answers": []map[string]interface{}{{
			"question_id": "approval", "selected_options": []string{"approve"},
		}},
	})
	response, err := h.handleAnswerQuestion(ctx, msg)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	assertWSErrorCode(t, response, ws.ErrorCodeForbidden)
}

// A failed bundle read must not let a principal caller fall through to the
// generic claim with the default human actor: the refusal is fail-closed.
func TestAgentPrincipalRefusedWhenBundleLookupFails(t *testing.T) {
	h := &Handlers{clarificationBundles: &fakeBundleLister{err: errors.New("store unavailable")}, logger: logger.Default()}
	ctx := mcpscope.WithPrincipal(context.Background(), mcpscope.Principal{
		CallerTaskID: "task-delegate", CallerSessionID: "session-delegate", Surface: "kanban-task",
	})
	msg := delegationMessage(t, ws.ActionMCPAnswerQuestion, map[string]interface{}{
		"pending_id": "pending-1",
		"answers": []map[string]interface{}{{
			"question_id": "approval", "selected_options": []string{"approve"},
		}},
	})
	response, err := h.handleAnswerQuestion(ctx, msg)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	assertWSErrorCode(t, response, ws.ErrorCodeInternalError)
}
