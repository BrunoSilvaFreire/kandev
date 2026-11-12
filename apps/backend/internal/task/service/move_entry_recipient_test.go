package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/task/models"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
)

// TestMoveTaskEntryOptionsRecipientValidation pins the task-scope rules that
// move.ValidateEntryOptions cannot see: a recipient must belong to the moved
// task and be non-terminal, a handoff attachment must belong to the task, and a
// forced new session is mutually exclusive with a chosen session.
func TestMoveTaskEntryOptionsRecipientValidation(t *testing.T) {
	svc, _, repo := createTestService(t)
	ctx := context.Background()
	seedMoveWorkflows(t, ctx, repo)
	seedMoveSteps(svc)
	createMoveTask(t, ctx, repo, "task-a", "wf-source", "step-source", nil)
	createMoveTask(t, ctx, repo, "task-b", "wf-source", "step-source", nil)

	now := time.Now().UTC()
	for _, session := range []*models.TaskSession{
		{ID: "sess-a", TaskID: "task-a", State: models.TaskSessionStateWaitingForInput, StartedAt: now, UpdatedAt: now},
		{ID: "sess-b", TaskID: "task-b", State: models.TaskSessionStateWaitingForInput, StartedAt: now, UpdatedAt: now},
		{ID: "sess-done", TaskID: "task-a", State: models.TaskSessionStateCompleted, StartedAt: now, UpdatedAt: now},
	} {
		must(t, repo.CreateTaskSession(ctx, session))
	}

	move := func(options *workflowmove.EntryOptions) error {
		_, err := svc.MoveTaskWithOptions(ctx, "task-a", "wf-target", "step-target", 0,
			MoveTaskOptions{EntryOptions: options})
		return err
	}

	if err := move(&workflowmove.EntryOptions{SessionID: "sess-b"}); !errors.Is(err, workflowmove.ErrRecipientSessionUnavailable) {
		t.Fatalf("cross-task recipient error = %v, want ErrRecipientSessionUnavailable", err)
	}
	if err := move(&workflowmove.EntryOptions{SessionID: "sess-done"}); !errors.Is(err, workflowmove.ErrRecipientSessionUnavailable) {
		t.Fatalf("terminal recipient error = %v, want ErrRecipientSessionUnavailable", err)
	}
	if err := move(&workflowmove.EntryOptions{SessionID: "sess-a", NewSession: true}); !errors.Is(err, workflowmove.ErrConflictingEntryRecipient) {
		t.Fatalf("mutually exclusive recipient error = %v, want ErrConflictingEntryRecipient", err)
	}
	if err := move(&workflowmove.EntryOptions{
		Handoff: &workflowmove.HandoffOptions{AttachedSessionIDs: []string{"sess-b"}},
	}); !errors.Is(err, workflowmove.ErrInvalidHandoffRequest) {
		t.Fatalf("cross-task attachment error = %v, want ErrInvalidHandoffRequest", err)
	}
	if err := move(&workflowmove.EntryOptions{SessionID: "sess-a"}); err != nil {
		t.Fatalf("valid recipient rejected: %v", err)
	}
}

// TestMoveTaskEntryOptionsHandoffSourceValidation pins the "≠ source" rule at
// task scope: the handoff source is the session active before the move, which
// step entry records, not the chosen recipient. Attaching that source is
// rejected; attaching the (different) recipient is allowed.
func TestMoveTaskEntryOptionsHandoffSourceValidation(t *testing.T) {
	svc, _, repo := createTestService(t)
	ctx := context.Background()
	seedMoveWorkflows(t, ctx, repo)
	seedMoveSteps(svc)
	createMoveTask(t, ctx, repo, "task-a", "wf-source", "step-source", nil)

	// Source: the primary active session. Recipient: a second non-terminal
	// session of the same task (non-primary, so the source stays deterministic).
	createMoveSession(t, ctx, repo, "sess-source", "task-a", models.TaskSessionStateWaitingForInput, models.ReviewStatusNone)
	now := time.Now().UTC()
	must(t, repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "sess-recipient", TaskID: "task-a", State: models.TaskSessionStateWaitingForInput,
		StartedAt: now.Add(time.Hour), UpdatedAt: now,
	}))

	move := func(options *workflowmove.EntryOptions) error {
		_, err := svc.MoveTaskWithOptions(ctx, "task-a", "wf-target", "step-target", 0,
			MoveTaskOptions{EntryOptions: options})
		return err
	}

	if err := move(&workflowmove.EntryOptions{
		Instructions: "go",
		Handoff:      &workflowmove.HandoffOptions{AttachedSessionIDs: []string{"sess-source"}},
	}); !errors.Is(err, workflowmove.ErrInvalidHandoffRequest) {
		t.Fatalf("source attachment error = %v, want ErrInvalidHandoffRequest", err)
	}
	if err := move(&workflowmove.EntryOptions{
		SessionID: "sess-recipient",
		Handoff:   &workflowmove.HandoffOptions{AttachedSessionIDs: []string{"sess-recipient"}},
	}); err != nil {
		t.Fatalf("recipient attachment rejected: %v", err)
	}
}

// TestMoveTaskEntryOptionsRejectOfficeRouting proves Office tasks own their
// session routing: an explicit recipient, a forced new session, or a handoff is
// refused before the move is accepted.
func TestMoveTaskEntryOptionsRejectOfficeRouting(t *testing.T) {
	svc, _, repo := createTestService(t)
	ctx := context.Background()
	seedMoveWorkflows(t, ctx, repo)
	seedMoveSteps(svc)
	createMoveTask(t, ctx, repo, "task-office", "wf-source", "step-source", nil)

	task, err := repo.GetTask(ctx, "task-office")
	if err != nil {
		t.Fatalf("load task: %v", err)
	}
	task.ProjectID = "proj-1"
	if err := repo.UpdateTask(ctx, task); err != nil {
		t.Fatalf("update task: %v", err)
	}

	_, err = svc.MoveTaskWithOptions(ctx, "task-office", "wf-target", "step-target", 0,
		MoveTaskOptions{EntryOptions: &workflowmove.EntryOptions{NewSession: true}})
	if !errors.Is(err, workflowmove.ErrEntryOptionsUnsupported) {
		t.Fatalf("office routing error = %v, want ErrEntryOptionsUnsupported", err)
	}
}
