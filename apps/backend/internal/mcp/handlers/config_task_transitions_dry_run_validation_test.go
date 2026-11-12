package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/authz"
	"github.com/kandev/kandev/internal/task/models"
	workflowmodels "github.com/kandev/kandev/internal/workflow/models"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// TestHandleMoveTask_DryRunValidatesLikeRealMove pins B2: the preview runs the
// same authorization, archived, target, and entry-option checks as a real move
// and rejects a request a real move would reject, without changing the task.
func TestHandleMoveTask_DryRunValidatesLikeRealMove(t *testing.T) {
	cases := []struct {
		name            string
		prepare         func(*testing.T, *sameStepMoveFixture) context.Context
		fields          map[string]interface{}
		wantCode        string
		wantDisposition string
	}{
		{
			name:     "unknown target step",
			fields:   map[string]interface{}{"workflow_step_id": "missing-step", "dry_run": true},
			wantCode: ws.ErrorCodeValidation,
		},
		{
			name: "target workflow in another workspace",
			prepare: func(t *testing.T, f *sameStepMoveFixture) context.Context {
				ctx := context.Background()
				now := time.Now().UTC()
				require.NoError(t, f.repo.CreateWorkspace(ctx, &models.Workspace{ID: "ws-other", Name: "Other", CreatedAt: now, UpdatedAt: now}))
				require.NoError(t, f.repo.CreateWorkflow(ctx, &models.Workflow{ID: "wf-other", WorkspaceID: "ws-other", Name: "Other", CreatedAt: now, UpdatedAt: now}))
				require.NoError(t, f.workflowRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{ID: "step-other", WorkflowID: "wf-other", Name: "Other", Position: 0, CreatedAt: now, UpdatedAt: now}))
				return ctx
			},
			fields:   map[string]interface{}{"workflow_id": "wf-other", "workflow_step_id": "step-other", "dry_run": true},
			wantCode: ws.ErrorCodeValidation,
		},
		{
			name: "archived task",
			prepare: func(t *testing.T, f *sameStepMoveFixture) context.Context {
				require.NoError(t, f.repo.ArchiveTask(context.Background(), f.taskID))
				return context.Background()
			},
			fields:   map[string]interface{}{"workflow_step_id": "step-next", "dry_run": true},
			wantCode: ws.ErrorCodeConflict,
		},
		{
			name:     "same-step request with entry options",
			fields:   map[string]interface{}{"entry_options": map[string]interface{}{"instructions": "handoff"}, "dry_run": true},
			wantCode: ws.ErrorCodeValidation,
		},
		{
			name: "workspace not writable",
			prepare: func(t *testing.T, f *sameStepMoveFixture) context.Context {
				require.NoError(t, f.repo.UpsertWorkspaceMember(context.Background(), &models.WorkspaceMember{
					WorkspaceID: f.workspaceID, UserID: "viewer", Role: string(authz.WorkspaceRoleViewer),
				}))
				return authn.WithIdentity(context.Background(), authn.Identity{UserID: "viewer", Role: authn.RoleMember})
			},
			fields:   map[string]interface{}{"workflow_step_id": "step-next", "dry_run": true},
			wantCode: ws.ErrorCodeForbidden,
		},
		{
			name:            "valid same-step preview is no_op",
			fields:          map[string]interface{}{"dry_run": true},
			wantDisposition: moveDispositionNoOp,
		},
		{
			name:            "valid step change preview would apply",
			fields:          map[string]interface{}{"workflow_step_id": "step-next", "dry_run": true},
			wantDisposition: moveDispositionWouldApply,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newSameStepMoveFixture(t)
			seedNextStep(t, fixture)
			ctx := context.Background()
			if tc.prepare != nil {
				ctx = tc.prepare(t, fixture)
			}
			response, err := fixture.handler(t, nil).handleMoveTask(ctx, fixture.message(t, tc.fields))
			require.NoError(t, err)

			if tc.wantCode != "" {
				assertWSError(t, response, tc.wantCode)
			} else {
				result := decodeDryRunResponse(t, response)
				assert.Equal(t, tc.wantDisposition, result.Disposition)
			}

			// A dry run never changes the stored step, whether it would apply or
			// was rejected.
			task, err := fixture.svc.GetTask(ctx, fixture.taskID)
			require.NoError(t, err)
			assert.Equal(t, fixture.stepID, task.WorkflowStepID)
		})
	}
}
