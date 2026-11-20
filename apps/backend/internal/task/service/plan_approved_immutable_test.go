// @doc-scout owner="task/service" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
package service

import (
	"context"
	"errors"
	"testing"

	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/task/models"
	sqliterepo "github.com/kandev/kandev/internal/task/repository/sqlite"
)

// approvedReceiptRepo makes the receipt authority deterministic without
// driving a full approval bundle through clarification.
type approvedReceiptRepo struct {
	*sqliterepo.Repository
	approved bool
}

func (r *approvedReceiptRepo) HasApprovedTaskPlanRevision(context.Context, string, string, string) (bool, error) {
	return r.approved, nil
}

// @covers AC1
func TestPlanService_ApprovedHeadIsImmutableToAgentWrites(t *testing.T) {
	ctx := context.Background()
	_, eventBus, repo := createTestService(t)
	seedTask(t, ctx, repo, "task-approved-immutable")
	log, _ := logger.NewLogger(logger.LoggingConfig{Level: "error", Format: "json", OutputPath: "stdout"})

	base := NewPlanService(repo, eventBus, log)
	created, err := base.CreatePlan(ctx, CreatePlanRequest{
		TaskID: "task-approved-immutable", Title: "Plan", Content: "# Plan\n\noriginal", AgentWrite: true,
	})
	if err != nil {
		t.Fatalf("create plan: %v", err)
	}

	approved := NewPlanService(&approvedReceiptRepo{Repository: repo, approved: true}, eventBus, log)
	_, err = approved.UpdatePlan(ctx, UpdatePlanRequest{
		TaskID: "task-approved-immutable", Content: "## note", Mode: PlanWriteModeAppend, AgentWrite: true,
	})
	var planErr *PlanSafetyError
	if !errors.As(err, &planErr) || planErr.Code != PlanErrorApprovedImmutable {
		t.Fatalf("append to approved head error = %v, want %s", err, PlanErrorApprovedImmutable)
	}
	if planErr.CurrentVersion != created.Plan.WriteVersion {
		t.Fatalf("current version = %q, want %q", planErr.CurrentVersion, created.Plan.WriteVersion)
	}

	events, listErr := repo.ListConductEvents(ctx, "task-approved-immutable", 10)
	if listErr != nil {
		t.Fatalf("list conduct events: %v", listErr)
	}
	if len(events) != 1 || events[0].Kind != models.ConductKindPlanImmutableViolation || events[0].Rule != models.ConductRulePlanImmutability {
		t.Fatalf("conduct events = %+v, want one plan immutability refusal", events)
	}

	// An explicit new revision is the sanctioned agent path, so it succeeds.
	if _, err := approved.UpdatePlan(ctx, UpdatePlanRequest{
		TaskID: "task-approved-immutable", Content: "# Plan\n\nrevised", AgentWrite: true, ForceNewRevision: true,
		ExpectedVersion: created.Plan.WriteVersion,
	}); err != nil {
		t.Fatalf("explicit new revision on approved head: %v", err)
	}
}

// @covers AC1
func TestPlanService_NeverApprovedHeadStaysEditable(t *testing.T) {
	ctx := context.Background()
	_, eventBus, repo := createTestService(t)
	seedTask(t, ctx, repo, "task-never-approved")
	log, _ := logger.NewLogger(logger.LoggingConfig{Level: "error", Format: "json", OutputPath: "stdout"})

	svc := NewPlanService(&approvedReceiptRepo{Repository: repo, approved: false}, eventBus, log)
	if _, err := svc.CreatePlan(ctx, CreatePlanRequest{
		TaskID: "task-never-approved", Content: "# Plan", AgentWrite: true,
	}); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if _, err := svc.UpdatePlan(ctx, UpdatePlanRequest{
		TaskID: "task-never-approved", Content: "## note", Mode: PlanWriteModeAppend, AgentWrite: true,
	}); err != nil {
		t.Fatalf("append to never-approved head: %v", err)
	}
	events, err := repo.ListConductEvents(ctx, "task-never-approved", 10)
	if err != nil {
		t.Fatalf("list conduct events: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("conduct events = %+v, want none for an allowed write", events)
	}
}
