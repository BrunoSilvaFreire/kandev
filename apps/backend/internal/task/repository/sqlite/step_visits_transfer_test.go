package sqlite

import (
	"context"
	"errors"
	"testing"

	"github.com/kandev/kandev/internal/task/models"
)

func TestTransferStepVisitCoordinatorReplacesOwner(t *testing.T) {
	repo := newStepTransitionsTestRepo(t)
	ctx := context.Background()
	task := createStepTransitionsTestTask(t, repo, "task-transfer", "wf-transfer", "step-implement")
	for _, id := range []string{"coordinator-a", "coordinator-b"} {
		if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: id, TaskID: task.ID}); err != nil {
			t.Fatalf("create session %s: %v", id, err)
		}
	}
	visitID, coordinator, err := repo.ClaimCurrentStepVisitCoordinator(ctx, task.ID, task.WorkflowStepID, "coordinator-a")
	if err != nil {
		t.Fatalf("claim coordinator: %v", err)
	}
	if coordinator != "coordinator-a" {
		t.Fatalf("coordinator = %q, want coordinator-a", coordinator)
	}
	if _, err := repo.TransferStepVisitCoordinator(ctx, task.ID, visitID, "coordinator-a", "coordinator-b"); err != nil {
		t.Fatalf("transfer coordinator: %v", err)
	}
	_, got, err := repo.GetStepVisitCoordinator(ctx, task.ID, task.WorkflowStepID)
	if err != nil {
		t.Fatalf("read coordinator after transfer: %v", err)
	}
	if got != "coordinator-b" {
		t.Fatalf("coordinator after transfer = %q, want coordinator-b", got)
	}
}

func TestTransferStepVisitCoordinatorRejectsStaleOwner(t *testing.T) {
	repo := newStepTransitionsTestRepo(t)
	ctx := context.Background()
	task := createStepTransitionsTestTask(t, repo, "task-transfer-stale", "wf-transfer", "step-implement")
	for _, id := range []string{"coordinator-a", "coordinator-b", "coordinator-c"} {
		if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: id, TaskID: task.ID}); err != nil {
			t.Fatalf("create session %s: %v", id, err)
		}
	}
	visitID, _, err := repo.ClaimCurrentStepVisitCoordinator(ctx, task.ID, task.WorkflowStepID, "coordinator-a")
	if err != nil {
		t.Fatalf("claim coordinator: %v", err)
	}
	if _, err := repo.TransferStepVisitCoordinator(ctx, task.ID, visitID, "coordinator-a", "coordinator-b"); err != nil {
		t.Fatalf("first transfer: %v", err)
	}
	if _, err := repo.TransferStepVisitCoordinator(ctx, task.ID, visitID, "coordinator-a", "coordinator-c"); !errors.Is(err, models.ErrStepVisitConflict) {
		t.Fatalf("stale transfer error = %v, want ErrStepVisitConflict", err)
	}
	_, got, err := repo.GetStepVisitCoordinator(ctx, task.ID, task.WorkflowStepID)
	if err != nil {
		t.Fatalf("read coordinator: %v", err)
	}
	if got != "coordinator-b" {
		t.Fatalf("coordinator after stale transfer = %q, want coordinator-b", got)
	}
}

func TestTransferStepVisitCoordinatorRejectsUnknownSession(t *testing.T) {
	repo := newStepTransitionsTestRepo(t)
	ctx := context.Background()
	task := createStepTransitionsTestTask(t, repo, "task-transfer-nosession", "wf-transfer", "step-implement")
	if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: "coordinator-a", TaskID: task.ID}); err != nil {
		t.Fatalf("create session: %v", err)
	}
	visitID, _, err := repo.ClaimCurrentStepVisitCoordinator(ctx, task.ID, task.WorkflowStepID, "coordinator-a")
	if err != nil {
		t.Fatalf("claim coordinator: %v", err)
	}
	if _, err := repo.TransferStepVisitCoordinator(ctx, task.ID, visitID, "coordinator-a", "session-ghost"); !errors.Is(err, models.ErrStepVisitConflict) {
		t.Fatalf("transfer to unknown session = %v, want ErrStepVisitConflict", err)
	}
}
