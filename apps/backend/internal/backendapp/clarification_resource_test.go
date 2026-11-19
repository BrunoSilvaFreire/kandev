package backendapp

import "testing"

// The MCP resource broker and the human notification providers must agree on
// what counts as a raised clarification question; this is the adapter that
// keeps the two from drifting.
func TestClarificationResourceTaskIDMatchesNotificationPredicate(t *testing.T) {
	question := map[string]interface{}{
		"type":           "clarification_request",
		"requests_input": true,
		"author_type":    "agent",
		"task_id":        "task-1",
		"session_id":     "session-1",
		"metadata":       map[string]interface{}{"pending_id": "pending-1"},
	}
	taskID, ok := clarificationResourceTaskID(question)
	if !ok || taskID != "task-1" {
		t.Fatalf("clarification task = %q, %v; want task-1, true", taskID, ok)
	}

	cases := map[string]map[string]interface{}{
		"agent message without a request": {
			"type": "text", "author_type": "agent", "task_id": "task-1", "session_id": "session-1",
		},
		"user-authored question": {
			"type": "clarification_request", "requests_input": true, "author_type": "user",
			"task_id": "task-1", "session_id": "session-1",
			"metadata": map[string]interface{}{"pending_id": "pending-1"},
		},
		"question without a pending id": {
			"type": "clarification_request", "requests_input": true, "author_type": "agent",
			"task_id": "task-1", "session_id": "session-1",
		},
		"question without a task": {
			"type": "clarification_request", "requests_input": true, "author_type": "agent",
			"session_id": "session-1",
			"metadata":   map[string]interface{}{"pending_id": "pending-1"},
		},
	}
	for name, payload := range cases {
		if taskID, ok := clarificationResourceTaskID(payload); ok {
			t.Fatalf("%s: unexpected clarification task %q", name, taskID)
		}
	}
}
