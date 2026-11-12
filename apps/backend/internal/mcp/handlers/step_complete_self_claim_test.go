package handlers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/task/models"
)

// TestAuthorizeWorkflowStepCoordinatorSelfClaimsForOwner covers AC-TASKS-BATCH-002.6:
// a non-spawned step owner recovers an unclaimed coordinator by atomically
// self-claiming, instead of failing closed with "has not been claimed".
func TestAuthorizeWorkflowStepCoordinatorSelfClaimsForOwner(t *testing.T) {
	_, repo := newTestTaskService(t)
	ctx := context.Background()
	seedStepCompleteTarget(t, repo, "task-self-claim", "session-owner", "step-gated", models.TaskSessionStateRunning)

	h := &Handlers{sessionRepo: repo}
	require.NoError(t, h.authorizeWorkflowStepCoordinator(ctx, "task-self-claim", "step-gated", "session-owner", true))

	_, coordinatorID, err := repo.GetStepVisitCoordinator(ctx, "task-self-claim", "step-gated")
	require.NoError(t, err)
	require.Equal(t, "session-owner", coordinatorID, "owner self-claim must persist the coordinator")
}

// TestAuthorizeWorkflowStepCoordinatorRejectsSpawnedWorkerSelfClaim verifies a
// session carrying a spawn_origin cannot self-claim the coordinator.
func TestAuthorizeWorkflowStepCoordinatorRejectsSpawnedWorkerSelfClaim(t *testing.T) {
	_, repo := newTestTaskService(t)
	ctx := context.Background()
	seedStepCompleteTarget(t, repo, "task-self-claim-worker", "session-worker", "step-gated", models.TaskSessionStateRunning)
	require.NoError(t, repo.SetSessionMetadataKey(ctx, "session-worker", models.SessionMetaKeySpawnOrigin, map[string]string{
		"task_id": "task-self-claim-worker", "session_id": "session-spawner",
	}))

	h := &Handlers{sessionRepo: repo}
	require.Error(t, h.authorizeWorkflowStepCoordinator(ctx, "task-self-claim-worker", "step-gated", "session-worker", true))

	_, coordinatorID, err := repo.GetStepVisitCoordinator(ctx, "task-self-claim-worker", "step-gated")
	require.NoError(t, err)
	require.Equal(t, "", coordinatorID, "a spawned worker must not claim the coordinator")
}
