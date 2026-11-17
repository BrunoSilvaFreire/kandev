package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	runsmodels "github.com/kandev/kandev/internal/runs/models"
)

var (
	ErrPlainTaskProfileMissing = errors.New("plain task profile missing")
	ErrPlainTaskRunBusy        = errors.New("plain task run session is busy")
	ErrPlainTaskRunRejected    = errors.New("plain task run identity rejected")
)

func (si *SchedulerIntegration) processPlainTaskRun(ctx context.Context, run *runsmodels.Run) {
	taskID := si.extractTaskID(run.Payload)
	if taskID == "" {
		si.cancelPlainTaskRun(ctx, run, "plain_run_missing_task")
		return
	}
	paused, err := si.svc.pauseGateState(ctx, run.WorkspaceID)
	if err != nil {
		if _, requeueErr := si.svc.repo.RequeueClaimedRun(ctx, run.ID); requeueErr != nil {
			si.logger.Warn("plain task run requeue after pause lookup failed", zap.String("run_id", run.ID), zap.Error(requeueErr))
		}
		return
	}
	if paused {
		_, _ = si.svc.FinishRun(ctx, run.ID, RunOutcomeWorkspacePaused)
		return
	}
	cancel, _, err := si.evaluateRunStaleness(ctx, run)
	if err != nil {
		_ = si.svc.HandleRunFailure(ctx, run, err)
		return
	}
	if cancel {
		si.cancelPlainTaskRun(ctx, run, "stale")
		return
	}
	if !si.checkoutTask(ctx, run, taskID, run.AgentProfileID) {
		return
	}
	sessionID, err := si.svc.plainTaskRunLauncher.LaunchPlainTaskRun(ctx, run, taskID)
	if errors.Is(err, ErrPlainTaskRunBusy) {
		si.releaseCheckoutIfNeeded(ctx, run)
		retryAt := time.Now().UTC().Add(5 * time.Second)
		if _, retryErr := si.svc.repo.ScheduleRetryIfClaimed(ctx, run.ID, retryAt, run.RetryCount); retryErr != nil {
			si.logger.Warn("plain task run busy retry failed", zap.String("run_id", run.ID), zap.Error(retryErr))
		}
		return
	}
	if errors.Is(err, ErrPlainTaskProfileMissing) || errors.Is(err, ErrPlainTaskRunRejected) {
		si.cancelPlainTaskRun(ctx, run, err.Error())
		return
	}
	if err != nil {
		si.releaseCheckoutIfNeeded(ctx, run)
		_ = si.svc.HandleRunFailure(ctx, run, err)
		return
	}
	if sessionID == "" {
		si.releaseCheckoutIfNeeded(ctx, run)
		_ = si.svc.HandleRunFailure(ctx, run, fmt.Errorf("plain task launch returned an empty session id"))
		return
	}
	wrote, err := si.svc.repo.SetRunSessionID(ctx, run.ID, sessionID)
	if err != nil || !wrote {
		si.logger.Error("plain task run session persistence failed", zap.String("run_id", run.ID), zap.String("session_id", sessionID), zap.Error(err))
		si.releaseCheckoutIfNeeded(ctx, run)
	}
}

func (si *SchedulerIntegration) cancelPlainTaskRun(ctx context.Context, run *runsmodels.Run, reason string) {
	si.releaseCheckoutIfNeeded(ctx, run)
	if _, err := si.svc.repo.CancelRun(ctx, run.ID, reason); err != nil {
		si.logger.Error("failed to cancel plain task run", zap.String("run_id", run.ID), zap.Error(err))
	}
}
