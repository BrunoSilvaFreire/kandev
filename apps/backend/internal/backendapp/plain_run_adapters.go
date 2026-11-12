package backendapp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	settingsstore "github.com/kandev/kandev/internal/agent/settings/store"
	"github.com/kandev/kandev/internal/office/service"
	"github.com/kandev/kandev/internal/orchestrator"
	orchexecutor "github.com/kandev/kandev/internal/orchestrator/executor"
	runsmodels "github.com/kandev/kandev/internal/runs/models"
	"github.com/kandev/kandev/internal/task/models"
	tasksqlite "github.com/kandev/kandev/internal/task/repository/sqlite"
	workflowrepo "github.com/kandev/kandev/internal/workflow/repository"
)

type plainTaskRunLauncher struct {
	profiles settingsstore.Repository
	tasks    *tasksqlite.Repository
	workflow *workflowrepo.Repository
	orch     *orchestrator.Service
}

func newPlainTaskRunLauncher(repos *Repositories, orch *orchestrator.Service) service.PlainTaskRunLauncher {
	return &plainTaskRunLauncher{profiles: repos.AgentSettings, tasks: repos.Task, workflow: repos.Workflow, orch: orch}
}

func (a *plainTaskRunLauncher) LaunchPlainTaskRun(ctx context.Context, run *runsmodels.Run, taskID string) (string, error) {
	if a.profiles == nil || a.tasks == nil || a.workflow == nil || a.orch == nil || run == nil {
		return "", service.ErrPlainTaskRunRejected
	}
	profile, err := a.profiles.GetAgentProfile(ctx, run.AgentProfileID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", service.ErrPlainTaskProfileMissing
	}
	if err != nil {
		return "", fmt.Errorf("read task profile: %w", err)
	}
	task, err := a.tasks.GetTask(ctx, taskID)
	if err != nil {
		return "", fmt.Errorf("read run task: %w", err)
	}
	if profile == nil || !profile.Enabled || profile.WorkspaceID != "" || task == nil || task.IsFromOffice ||
		task.ID != taskID || task.WorkspaceID != run.WorkspaceID ||
		task.AssigneeAgentProfileID != run.AgentProfileID {
		return "", service.ErrPlainTaskRunRejected
	}
	step, err := a.workflow.GetStep(ctx, task.WorkflowStepID)
	if err != nil {
		return "", fmt.Errorf("read run task step: %w", err)
	}
	if step == nil || step.AgentProfileID != run.AgentProfileID {
		return "", service.ErrPlainTaskRunRejected
	}
	prompt := strings.TrimSpace(service.ParseRunPayload(run.Payload)["prompt"])
	if prompt == "" {
		prompt = "Continue working on this task: " + task.Title + "\n\n" + task.Description
	}

	session, err := a.tasks.GetTaskSessionByTaskAndAgent(ctx, taskID, run.AgentProfileID)
	if err != nil && !errors.Is(err, models.ErrTaskSessionNotFound) && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("read task profile session: %w", err)
	}
	intent := orchestrator.IntentStart
	sessionID := ""
	if session != nil {
		if session.TaskID != taskID || session.AgentProfileID != run.AgentProfileID {
			return "", service.ErrPlainTaskRunRejected
		}
		if session.State == models.TaskSessionStateRunning || session.State == models.TaskSessionStateStarting {
			return "", service.ErrPlainTaskRunBusy
		}
		if session.State == models.TaskSessionStateCreated || session.State == models.TaskSessionStateWaitingForInput {
			turn, turnErr := activeTaskTurnOrNil(ctx, a.tasks, session.ID)
			if turnErr != nil {
				return "", fmt.Errorf("read active task turn: %w", turnErr)
			}
			if turn != nil {
				return "", service.ErrPlainTaskRunBusy
			}
			intent = orchestrator.IntentStartCreated
			sessionID = session.ID
		}
	}
	response, err := a.orch.LaunchSession(ctx, &orchestrator.LaunchSessionRequest{
		TaskID: taskID, SessionID: sessionID, Intent: intent, AgentProfileID: run.AgentProfileID,
		ProfileExplicit: true, Prompt: prompt, WorkflowStepID: task.WorkflowStepID,
		Priority: task.Priority, AutoStart: true, RunID: run.ID,
	})
	if err != nil {
		if errors.Is(err, orchexecutor.ErrExecutionAlreadyRunning) {
			return "", service.ErrPlainTaskRunBusy
		}
		return "", err
	}
	if response == nil || response.SessionID == "" {
		return "", fmt.Errorf("task launch returned no session id")
	}
	return response.SessionID, nil
}
