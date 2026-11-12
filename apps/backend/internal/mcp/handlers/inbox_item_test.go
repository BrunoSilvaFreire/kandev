package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/task/models"
	ws "github.com/kandev/kandev/pkg/websocket"
)

type inboxSidecarWrite struct {
	userID      string
	pendingID   string
	state       models.ClarificationSidecarState
	snoozeUntil *time.Time
}

type fakeInboxItemStore struct {
	writes   []inboxSidecarWrite
	deletes  []inboxSidecarWrite
	state    map[string]models.ClarificationSidecarState
	writeErr error
}

func newFakeInboxItemStore() *fakeInboxItemStore {
	return &fakeInboxItemStore{state: map[string]models.ClarificationSidecarState{}}
}

func (f *fakeInboxItemStore) UpsertClarificationInboxSidecar(_ context.Context, userID, pendingID string, state models.ClarificationSidecarState, snoozeUntil *time.Time, _ time.Time) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	f.writes = append(f.writes, inboxSidecarWrite{userID: userID, pendingID: pendingID, state: state, snoozeUntil: snoozeUntil})
	f.state[pendingID] = state
	return nil
}

func (f *fakeInboxItemStore) DeleteClarificationInboxSidecar(_ context.Context, userID, pendingID string) error {
	f.deletes = append(f.deletes, inboxSidecarWrite{userID: userID, pendingID: pendingID})
	delete(f.state, pendingID)
	return nil
}

// @covers AC-TASKS-MCPOPS-005.2
func TestHandleManageInboxItem_RoundTrip(t *testing.T) {
	svc, repo := newTestTaskService(t)
	ctx := context.Background()
	seedBundle(t, ctx, svc, repo, "pending-inbox-1")

	store := clarification.NewStore(time.Minute)
	handler := &Handlers{
		taskSvc:               svc,
		clarificationResolver: newTestResolver(t, store, repo, svc),
		inboxItemStore:        newFakeInboxItemStore(),
		logger:                testLogger(t),
	}
	sidecar := handler.inboxItemStore.(*fakeInboxItemStore)

	dismiss, err := handler.handleManageInboxItem(ctx, makeWSMessage(t, ws.ActionMCPManageInboxItem, map[string]interface{}{
		"pending_id": "pending-inbox-1", "action": "dismiss",
	}))
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, dismiss.Type, "payload: %s", string(dismiss.Payload))
	assert.Equal(t, models.ClarificationSidecarDismissed, sidecar.state["pending-inbox-1"])

	snooze, err := handler.handleManageInboxItem(ctx, makeWSMessage(t, ws.ActionMCPManageInboxItem, map[string]interface{}{
		"pending_id": "pending-inbox-1", "action": "snooze", "snooze_duration": "1h",
	}))
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, snooze.Type, "payload: %s", string(snooze.Payload))
	assert.Equal(t, models.ClarificationSidecarSnoozed, sidecar.state["pending-inbox-1"])
	last := sidecar.writes[len(sidecar.writes)-1]
	require.NotNil(t, last.snoozeUntil)
	assert.WithinDuration(t, time.Now().UTC().Add(time.Hour), *last.snoozeUntil, 30*time.Second)

	restore, err := handler.handleManageInboxItem(ctx, makeWSMessage(t, ws.ActionMCPManageInboxItem, map[string]interface{}{
		"pending_id": "pending-inbox-1", "action": "restore",
	}))
	require.NoError(t, err)
	require.Equal(t, ws.MessageTypeResponse, restore.Type, "payload: %s", string(restore.Payload))
	_, stillHidden := sidecar.state["pending-inbox-1"]
	assert.False(t, stillHidden)
	assert.Len(t, sidecar.deletes, 1)
}

// @covers AC-TASKS-MCPOPS-005.2
func TestHandleManageInboxItem_RejectsInvalidDuration(t *testing.T) {
	svc, repo := newTestTaskService(t)
	ctx := context.Background()
	seedBundle(t, ctx, svc, repo, "pending-inbox-2")

	handler := &Handlers{
		taskSvc:               svc,
		clarificationResolver: newTestResolver(t, clarification.NewStore(time.Minute), repo, svc),
		inboxItemStore:        newFakeInboxItemStore(),
		logger:                testLogger(t),
	}
	sidecar := handler.inboxItemStore.(*fakeInboxItemStore)

	response, err := handler.handleManageInboxItem(ctx, makeWSMessage(t, ws.ActionMCPManageInboxItem, map[string]interface{}{
		"pending_id": "pending-inbox-2", "action": "snooze", "snooze_duration": "2h",
	}))
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeValidation)
	assert.Empty(t, sidecar.writes)
}

// @covers AC-TASKS-MCPOPS-005.2
func TestHandleManageInboxItem_UnknownBundle(t *testing.T) {
	svc, repo := newTestTaskService(t)
	ctx := context.Background()
	handler := &Handlers{
		taskSvc:               svc,
		clarificationResolver: newTestResolver(t, clarification.NewStore(time.Minute), repo, svc),
		inboxItemStore:        newFakeInboxItemStore(),
		logger:                testLogger(t),
	}
	response, err := handler.handleManageInboxItem(ctx, makeWSMessage(t, ws.ActionMCPManageInboxItem, map[string]interface{}{
		"pending_id": "does-not-exist", "action": "dismiss",
	}))
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeNotFound)
}
