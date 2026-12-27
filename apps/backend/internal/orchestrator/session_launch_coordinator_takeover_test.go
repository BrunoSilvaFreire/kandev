package orchestrator

import (
	"context"
	"strings"
	"testing"

	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/orchestrator/executor"
	"github.com/kandev/kandev/internal/task/models"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
)

// TestLaunchSession_UserActionTakesOverIdleStepVisitCoordinator pins the
// activation-source wiring from session.launch through launchStart into
// startTask. launchStart must forward req.ActivationSource so the explicit
// human idle-takeover allowance can fire; otherwise a new session on a
// signal-gated step is always refused while an earlier coordinator remains.
func TestLaunchSession_UserActionTakesOverIdleStepVisitCoordinator(t *testing.T) {
	tests := []struct {
		name        string
		ctx         context.Context
		wantSuccess bool
	}{
		{
			name:        "authenticated user action transfers idle coordinator",
			ctx:         authn.WithIdentity(context.Background(), authn.Identity{UserID: "default-user"}),
			wantSuccess: true,
		},
		{
			name:        "anonymous user action is refused",
			ctx:         context.Background(),
			wantSuccess: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const taskID = "task-coordinator-takeover"
			const oldCoordinator = "old-coordinator"
			repo := setupTestRepo(t)
			seedClaimedStepVisit(t, repo, taskID, "step1", oldCoordinator)
			setCoordinatorSessionState(t, repo, oldCoordinator, models.TaskSessionStateWaitingForInput)

			taskRepo := newMockTaskRepo()
			taskRepo.tasks[taskID] = &v1.Task{
				ID: taskID, WorkspaceID: "ws1", Title: "Coordinator takeover",
				Description: "run it", State: v1.TaskStateInProgress,
			}

			stepGetter := newMockStepGetter()
			stepGetter.steps["step1"] = &wfmodels.WorkflowStep{
				ID: "step1", WorkflowID: "wf1", Name: "Architect",
				AutoAdvanceRequiresSignal: true,
			}

			var captured *executor.LaunchAgentRequest
			agentMgr := &mockAgentManager{
				launchAgentFunc: func(_ context.Context, req *executor.LaunchAgentRequest) (*executor.LaunchAgentResponse, error) {
					captured = req
					return &executor.LaunchAgentResponse{AgentExecutionID: "exec-1", Status: v1.AgentStatusStarting}, nil
				},
			}
			svc := createTestServiceWithScheduler(repo, stepGetter, taskRepo, agentMgr)

			resp, err := svc.LaunchSession(tt.ctx, &LaunchSessionRequest{
				TaskID:           taskID,
				Intent:           IntentStart,
				AgentProfileID:   "profile-claude",
				ProfileExplicit:  true,
				Prompt:           "do the work",
				ActivationSource: LaunchActivationSourceUserAction,
			})
			if !tt.wantSuccess {
				if err == nil || !strings.Contains(err.Error(), "claim workflow-step coordinator before launch") {
					t.Fatalf("LaunchSession error = %v, want coordinator refusal", err)
				}
				_, owner, getErr := repo.GetStepVisitCoordinator(context.Background(), taskID, "step1")
				if getErr != nil {
					t.Fatalf("get step visit coordinator: %v", getErr)
				}
				if owner != oldCoordinator {
					t.Fatalf("coordinator = %q, want %q", owner, oldCoordinator)
				}
				return
			}
			if err != nil {
				t.Fatalf("LaunchSession returned error: %v", err)
			}
			if captured == nil {
				t.Fatal("LaunchAgent was never called")
			}
			if captured.AgentProfileID != "profile-claude" {
				t.Fatalf("launched agent profile = %q, want profile-claude", captured.AgentProfileID)
			}
			if resp == nil || resp.SessionID == "" {
				t.Fatalf("LaunchSession response missing session id: %+v", resp)
			}
			_, owner, getErr := repo.GetStepVisitCoordinator(context.Background(), taskID, "step1")
			if getErr != nil {
				t.Fatalf("get step visit coordinator: %v", getErr)
			}
			if owner != resp.SessionID {
				t.Fatalf("coordinator = %q, want new session %q", owner, resp.SessionID)
			}
		})
	}
}
