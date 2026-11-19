package handlers

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/auth/authn"
	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// Acceptance test for the in-session subscribe authorization path
// (docs/specs/tasks/system-design/mcp-task-state-resources.md).
//
// agentctl cannot read a task row, so an in-session resources/subscribe is
// always decided here, under the principal the lifecycle stream manager derived
// from the registered execution. The test drives the same handler → task
// service chain production uses.

// A8: an in-session agent subscribing to a foreign task is denied with the same
// named refusal as the external endpoint, and a miss is indistinguishable from a
// denial.
func TestAcceptanceA8InSessionDeniedSubscribe(t *testing.T) {
	svc, repo := newTestTaskService(t)
	ownerA := seedOwnedTask(t, svc, repo, "resource-a", "user-a")
	ownerB := seedOwnedTask(t, svc, repo, "resource-b", "user-b")

	h := &Handlers{taskSvc: svc, logger: testLogger(t).WithFields()}
	dispatcher := ws.NewDispatcher()
	dispatcher.RegisterFunc(ws.ActionMCPResourceAuthorizeSubscribe, h.handleAuthorizeResource)
	resolver := mcpscope.NewResolver(repo, stubIdentityLookup{
		"user-a": {UserID: "user-a", Role: authn.RoleMember},
		"user-b": {UserID: "user-b", Role: authn.RoleMember},
	}, func() bool { return true }, testLogger(t))

	dispatch := func(t *testing.T, streamTaskID, uri string) *ws.Message {
		t.Helper()
		ctx, err := resolver.Scope(context.Background(), streamTaskID)
		require.NoError(t, err)
		response, err := dispatcher.Dispatch(ctx, makeWSMessage(t, ws.ActionMCPResourceAuthorizeSubscribe,
			map[string]interface{}{"uri": uri}))
		require.NoError(t, err)
		require.NotNil(t, response)
		return response
	}

	own := dispatch(t, ownerA.taskID, "tasks://"+ownerA.taskID)
	assert.Equal(t, ws.MessageTypeResponse, own.Type, "an agent must be able to subscribe to its own task")

	board := dispatch(t, ownerA.taskID, "tasks://board")
	assert.Equal(t, ws.MessageTypeResponse, board.Type, "the board resource is scoped by its own read")

	foreign := dispatch(t, ownerA.taskID, "tasks://"+ownerB.taskID)
	require.Equal(t, ws.MessageTypeError, foreign.Type, "user A's agent must not subscribe to user B's task")
	foreignCode, foreignMessage := errorFields(t, foreign)

	miss := dispatch(t, ownerA.taskID, "tasks://00000000-0000-0000-0000-000000000000")
	require.Equal(t, ws.MessageTypeError, miss.Type)
	missCode, missMessage := errorFields(t, miss)

	assert.Equal(t, ws.ErrorCodeNotFound, foreignCode)
	assert.Equal(t, taskResourceNotVisibleMessage, foreignMessage)
	assert.Equal(t, foreignCode, missCode, "a denial and a miss must not be distinguishable")
	assert.Equal(t, foreignMessage, missMessage, "a denial and a miss must not be distinguishable")

	malformed := dispatch(t, ownerA.taskID, "nonsense://not-a-resource")
	require.Equal(t, ws.MessageTypeError, malformed.Type)
	malformedCode, malformedMessage := errorFields(t, malformed)
	assert.Equal(t, ws.ErrorCodeValidation, malformedCode)
	assert.Equal(t, taskResourceMalformedMessage, malformedMessage)
}

func errorFields(t *testing.T, message *ws.Message) (string, string) {
	t.Helper()
	var payload ws.ErrorPayload
	require.NoError(t, json.Unmarshal(message.Payload, &payload))
	return payload.Code, payload.Message
}
