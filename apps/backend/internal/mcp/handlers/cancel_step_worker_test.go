package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/task/models"
	ws "github.com/kandev/kandev/pkg/websocket"
)

type updatingWorkerSessionStopper struct {
	repo interface {
		UpdateTaskSessionState(context.Context, string, models.TaskSessionState, string) error
	}
	calls        []string
	leaveRunning bool
}

func (s *updatingWorkerSessionStopper) StopSession(ctx context.Context, sessionID, _ string, _ bool) error {
	s.calls = append(s.calls, sessionID)
	if s.leaveRunning {
		return nil
	}
	return s.repo.UpdateTaskSessionState(ctx, sessionID, models.TaskSessionStateCancelled, "")
}

func TestHandleCancelStepWorker_OnlyCoordinatorCanCancelSpawnedSameVisitWorker(t *testing.T) {
	ctx := context.Background()
	f := newSameStepMoveFixture(t)
	now := time.Now().UTC()
	require.NoError(t, f.repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "session-coordinator", TaskID: f.taskID, State: models.TaskSessionStateRunning, StartedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, f.repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "session-worker", TaskID: f.taskID, State: models.TaskSessionStateRunning,
		Metadata:  map[string]interface{}{models.SessionMetaKeySpawnOrigin: map[string]string{"task_id": f.taskID, "session_id": "session-coordinator"}},
		StartedAt: now, UpdatedAt: now,
	}))
	_, coordinatorID, err := f.repo.ClaimCurrentStepVisitCoordinator(ctx, f.taskID, f.stepID, "session-coordinator")
	require.NoError(t, err)
	require.Equal(t, "session-coordinator", coordinatorID)
	stopper := &updatingWorkerSessionStopper{repo: f.repo}
	h := &Handlers{taskSvc: f.svc, sessionRepo: f.repo, workerSessionStopper: stopper, logger: testLogger(t).WithFields()}

	for _, senderTaskID := range []string{f.taskID, "other-task"} {
		wrongCaller := makeWSMessage(t, ws.ActionMCPCancelStepWorker, map[string]interface{}{
			"task_id": f.taskID, "worker_session_id": "session-worker", "sender_task_id": senderTaskID, "sender_session_id": "session-other",
		})
		response, err := h.handleCancelStepWorker(ctx, wrongCaller)
		require.NoError(t, err)
		assertWSError(t, response, ws.ErrorCodeForbidden)
		require.Empty(t, stopper.calls)
	}
	visitID, _, err := f.repo.GetStepVisitCoordinator(ctx, f.taskID, f.stepID)
	require.NoError(t, err)
	_, err = f.db.ExecContext(ctx, f.db.Rebind(`INSERT INTO task_step_visits (visit_id, task_id, workflow_id, step_id, entry_ordinal, provenance) VALUES (?, ?, ?, ?, ?, 'activation_baseline')`),
		"historical-visit", f.taskID, f.workflowID, f.stepID, -1)
	require.NoError(t, err)
	require.NoError(t, f.repo.ReassignSessionStepVisit(ctx, f.taskID, "session-worker", "historical-visit", visitID, now))
	wrongVisit := makeWSMessage(t, ws.ActionMCPCancelStepWorker, map[string]interface{}{
		"task_id": f.taskID, "worker_session_id": "session-worker", "sender_task_id": f.taskID, "sender_session_id": "session-coordinator",
	})
	response, err := h.handleCancelStepWorker(ctx, wrongVisit)
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeForbidden)
	require.Empty(t, stopper.calls)
	require.NoError(t, f.repo.ReassignSessionStepVisit(ctx, f.taskID, "session-worker", visitID, "historical-visit", now))
	staleSession := makeWSMessage(t, ws.ActionMCPCancelStepWorker, map[string]interface{}{
		"task_id": f.taskID, "worker_session_id": "stale-session", "sender_task_id": f.taskID, "sender_session_id": "session-coordinator",
	})
	response, err = h.handleCancelStepWorker(ctx, staleSession)
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeNotFound)
	require.Empty(t, stopper.calls)

	request := makeWSMessage(t, ws.ActionMCPCancelStepWorker, map[string]interface{}{
		"task_id": f.taskID, "worker_session_id": "session-worker", "sender_task_id": f.taskID, "sender_session_id": "session-coordinator",
	})
	response, err = h.handleCancelStepWorker(ctx, request)
	require.NoError(t, err)
	var result struct {
		Status string                  `json:"status"`
		State  models.TaskSessionState `json:"state"`
	}
	require.NoError(t, response.ParsePayload(&result))
	require.Equal(t, "stopped", result.Status)
	require.Equal(t, models.TaskSessionStateCancelled, result.State)
	require.Equal(t, []string{"session-worker"}, stopper.calls)

	require.NoError(t, f.repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "session-worker-still-running", TaskID: f.taskID, State: models.TaskSessionStateRunning,
		Metadata:  map[string]interface{}{models.SessionMetaKeySpawnOrigin: map[string]string{"task_id": f.taskID, "session_id": "session-coordinator"}},
		StartedAt: now, UpdatedAt: now,
	}))
	stopper.leaveRunning = true
	request = makeWSMessage(t, ws.ActionMCPCancelStepWorker, map[string]interface{}{
		"task_id": f.taskID, "worker_session_id": "session-worker-still-running", "sender_task_id": f.taskID, "sender_session_id": "session-coordinator",
	})
	response, err = h.handleCancelStepWorker(ctx, request)
	require.NoError(t, err)
	assertWSError(t, response, ws.ErrorCodeConflict)
	require.Equal(t, models.TaskSessionStateRunning, loadWorkerState(t, f.repo, "session-worker-still-running"))
}

func loadWorkerState(t *testing.T, repo interface {
	GetTaskSession(context.Context, string) (*models.TaskSession, error)
}, sessionID string) models.TaskSessionState {
	t.Helper()
	session, err := repo.GetTaskSession(context.Background(), sessionID)
	require.NoError(t, err)
	return session.State
}
