package mcp

import (
	"context"
	"encoding/json"
	"testing"

	ws "github.com/kandev/kandev/pkg/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type criteriaChangeRequestBackend struct {
	actions []string
	payload map[string]interface{}
}

func (b *criteriaChangeRequestBackend) RequestPayload(_ context.Context, action string, payload, result interface{}) error {
	b.actions = append(b.actions, action)
	switch action {
	case ws.ActionMCPGetTaskCompletionGate:
		return decodeTestBackendResponse(map[string]interface{}{
			"revision": float64(7), "current_plan_write_version": "write-r9",
			"criteria": []map[string]interface{}{{
				"id": "I3", "description": "Old I3",
				"evidence_subject": map[string]interface{}{"kind": "plan_increment", "id": "I3"},
			}},
		}, result)
	case ws.ActionMCPGetTaskPlan:
		return decodeTestBackendResponse(map[string]interface{}{"version": "write-r9"}, result)
	case ws.ActionMCPAskUserQuestion:
		encoded, _ := json.Marshal(payload)
		_ = json.Unmarshal(encoded, &b.payload)
		return decodeTestBackendResponse(map[string]interface{}{"approval": map[string]interface{}{
			"decision": "approve", "feedback": "Reviewed", "subject_edited": false, "current_version": "write-r9",
		}}, result)
	default:
		return nil
	}
}

func decodeTestBackendResponse(response, result interface{}) error {
	encoded, err := json.Marshal(response)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, result)
}

func TestRequestApprovalToolRegisteredInTaskMode(t *testing.T) {
	log := newTestLogger(t)
	backend := NewChannelBackendClient(log)
	defer backend.Close()

	s := New(backend, "test-session", "test-task", 10005, log, "", false, ModeTask)
	assert.Contains(t, getRegisteredToolNames(s), "request_approval_kandev")
}

func TestValidateApprovalRequestArgs(t *testing.T) {
	require.Nil(t, validateApprovalRequestArgs("task_plan", "", "", "Plan", "summary"))
	require.NotNil(t, validateApprovalRequestArgs("document", "", "", "Plan", "summary"))
	require.Nil(t, validateApprovalRequestArgs("document", "review", "", "Plan", "summary"))
	require.NotNil(t, validateApprovalRequestArgs("nope", "", "", "Plan", "summary"))
	require.NotNil(t, validateApprovalRequestArgs("task_plan", "", "", "", "summary"))
	require.NotNil(t, validateApprovalRequestArgs("task_plan", "", "", "Plan", ""))
	require.NotNil(t, validateApprovalRequestArgs("task_plan", "", "", string(make([]rune, 61)), "summary"))
	require.Nil(t, validateApprovalRequestArgs("task_completion_criterion", "", "I1", "Plan", "summary"))
	require.NotNil(t, validateApprovalRequestArgs("task_completion_criterion", "", "", "Plan", "summary"))
	require.Nil(t, validateApprovalRequestArgs("task_completion_criteria_change", "", "", "Criteria update", "summary"))
}

func TestExtractApprovalOutcomeShape(t *testing.T) {
	result := map[string]interface{}{
		"approval": map[string]interface{}{
			"decision":        "revise",
			"feedback":        "tighten scope",
			"plan_comments":   "### Plan Comments\n\n> fix\n",
			"comment_ids":     []interface{}{"c1"},
			"subject_edited":  true,
			"current_version": "v3",
		},
	}
	toolResult := extractApprovalOutcome(result)
	require.NotNil(t, toolResult)
	require.NotNil(t, toolResult.StructuredContent)
	out, ok := toolResult.StructuredContent.(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "revise", out["decision"])
	assert.Equal(t, "tighten scope", out["feedback"])
	assert.Equal(t, true, out["subject_edited"])
	assert.Equal(t, "v3", out["current_version"])
}

func TestRequestApprovalCriteriaChangeCapturesCurrentScopeBeforeInboxRequest(t *testing.T) {
	backend := &criteriaChangeRequestBackend{}
	server := newTaskModeServer(t, backend, "task-current")
	server.sessionID = "session-current"
	result := callTool(t, server, "request_approval_kandev", map[string]interface{}{
		"subject": "task_completion_criteria_change",
		"title":   "Replace I3",
		"summary": "The approved plan changes the remaining work.",
		"criteria_change": map[string]interface{}{
			"expected_revision": float64(7),
			"plan_revision_id":  "plan-revision-9",
			"proposed_criteria": []map[string]interface{}{{
				"id": "I3", "description": "Replacement I3",
				"evidence_subject": map[string]interface{}{"kind": "plan_increment", "id": "I3"},
			}},
			"rationale": "The current approved plan replaces I3.",
		},
	})
	require.False(t, result.IsError)
	assert.Equal(t, []string{ws.ActionMCPGetTaskCompletionGate, ws.ActionMCPGetTaskPlan, ws.ActionMCPAskUserQuestion}, backend.actions)
	require.NotNil(t, backend.payload)
	approval, ok := backend.payload["approval"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "task_completion_criteria_change", approval["subject"])
	change, ok := approval["criteria_change"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, float64(7), change["expected_revision"])
	assert.Equal(t, "plan-revision-9", change["plan_revision_id"])
	assert.Equal(t, "write-r9", change["plan_write_version"])
	old, ok := change["old_criteria"].([]interface{})
	require.True(t, ok)
	require.Len(t, old, 1)
	assert.Equal(t, "Old I3", old[0].(map[string]interface{})["description"])
	proposed, ok := change["proposed_criteria"].([]interface{})
	require.True(t, ok)
	require.Len(t, proposed, 1)
	assert.Equal(t, "Replacement I3", proposed[0].(map[string]interface{})["description"])
	assert.NotContains(t, approval, "actor_id")
}
