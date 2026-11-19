package service

import (
	"context"
	"testing"
	"time"

	mcpscope "github.com/kandev/kandev/internal/mcp/scope"
	"github.com/kandev/kandev/internal/task/models"
)

// A delegated approval must be able to prove who wrote the plan. Agent writes
// through an in-session MCP call stamp the writing session and profile; a
// browser write leaves them empty, which is truthful and fails the delegated
// path closed rather than guessing an author.
func TestPlanServiceStampsAgentProducerIdentity(t *testing.T) {
	svc, _, repo := createTestPlanService(t)
	ctx := context.Background()
	seedTask(t, ctx, repo, "task-provenance")
	if err := repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "session-provenance", TaskID: "task-provenance", AgentProfileID: "prof-architect",
	}); err != nil {
		t.Fatalf("create session: %v", err)
	}

	agentCtx := mcpscope.WithPrincipal(ctx, mcpscope.Principal{
		CallerTaskID: "task-provenance", CallerSessionID: "session-provenance", Surface: "kanban-task",
	})
	if _, err := svc.CreatePlan(agentCtx, CreatePlanRequest{
		TaskID: "task-provenance", Title: "Plan", Content: "Agent plan", CreatedBy: "agent",
	}); err != nil {
		t.Fatalf("agent plan: %v", err)
	}
	revision, err := repo.GetLatestTaskPlanRevision(ctx, "task-provenance")
	if err != nil || revision == nil {
		t.Fatalf("latest revision: %v %v", revision, err)
	}
	if revision.AuthorSessionID != "session-provenance" || revision.AuthorProfileID != "prof-architect" {
		t.Fatalf("agent authorship = %q/%q", revision.AuthorSessionID, revision.AuthorProfileID)
	}

	if _, err := svc.UpdatePlan(ctx, UpdatePlanRequest{
		TaskID: "task-provenance", Content: "Owner edit", CreatedBy: "user", Mode: PlanWriteModeReplace,
	}); err != nil {
		t.Fatalf("browser plan: %v", err)
	}
	revision, err = repo.GetLatestTaskPlanRevision(ctx, "task-provenance")
	if err != nil || revision == nil {
		t.Fatalf("latest revision after browser write: %v %v", revision, err)
	}
	if revision.AuthorSessionID != "" || revision.AuthorProfileID != "" {
		t.Fatalf("browser write claimed producing identity: %q/%q", revision.AuthorSessionID, revision.AuthorProfileID)
	}
}

// The producing identity is part of the plan-revision coalesce key. Folding a
// second session's edit into the first session's revision would leave the row
// claiming an author that did not write it, and a delegate answering that
// revision's approval would then be approving its own content.
func TestPlanServiceDoesNotCoalesceAcrossAgentSessions(t *testing.T) {
	svc, _, repo := createTestPlanService(t)
	svc.coalesceWindow = time.Minute
	ctx := context.Background()
	seedTask(t, ctx, repo, "task-coalesce")
	for _, session := range []*models.TaskSession{
		{ID: "session-a", TaskID: "task-coalesce", AgentProfileID: "prof-a"},
		{ID: "session-b", TaskID: "task-coalesce", AgentProfileID: "prof-b"},
	} {
		if err := repo.CreateTaskSession(ctx, session); err != nil {
			t.Fatalf("create session %s: %v", session.ID, err)
		}
	}
	writerCtx := func(sessionID string) context.Context {
		return mcpscope.WithPrincipal(ctx, mcpscope.Principal{
			CallerTaskID: "task-coalesce", CallerSessionID: sessionID, Surface: "kanban-task",
		})
	}

	if _, err := svc.CreatePlan(writerCtx("session-a"), CreatePlanRequest{
		TaskID: "task-coalesce", Title: "Plan", Content: "First agent plan", CreatedBy: "agent",
	}); err != nil {
		t.Fatalf("first agent plan: %v", err)
	}
	if _, err := svc.UpdatePlan(writerCtx("session-b"), UpdatePlanRequest{
		TaskID: "task-coalesce", Content: "Second agent edit", CreatedBy: "agent", Mode: PlanWriteModeReplace,
	}); err != nil {
		t.Fatalf("second agent edit: %v", err)
	}

	revisions, err := repo.ListTaskPlanRevisions(ctx, "task-coalesce", 0)
	if err != nil {
		t.Fatalf("list revisions: %v", err)
	}
	if len(revisions) != 2 {
		t.Fatalf("revision count = %d, want 2 (a different session must append)", len(revisions))
	}
	if revisions[0].AuthorSessionID != "session-b" || revisions[0].AuthorProfileID != "prof-b" {
		t.Fatalf("latest authorship = %q/%q, want session-b/prof-b",
			revisions[0].AuthorSessionID, revisions[0].AuthorProfileID)
	}
	if revisions[1].AuthorSessionID != "session-a" || revisions[1].AuthorProfileID != "prof-a" {
		t.Fatalf("first authorship = %q/%q, want session-a/prof-a",
			revisions[1].AuthorSessionID, revisions[1].AuthorProfileID)
	}
}

// Repeated writes by one agent session still coalesce inside the window; the
// identity check narrows coalescing, it does not disable it.
func TestPlanServiceStillCoalescesOneAgentSessionInsideTheWindow(t *testing.T) {
	svc, _, repo := createTestPlanService(t)
	svc.coalesceWindow = time.Minute
	ctx := context.Background()
	seedTask(t, ctx, repo, "task-coalesce-same")
	if err := repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: "session-only", TaskID: "task-coalesce-same", AgentProfileID: "prof-only",
	}); err != nil {
		t.Fatalf("create session: %v", err)
	}
	writerCtx := mcpscope.WithPrincipal(ctx, mcpscope.Principal{
		CallerTaskID: "task-coalesce-same", CallerSessionID: "session-only", Surface: "kanban-task",
	})
	if _, err := svc.CreatePlan(writerCtx, CreatePlanRequest{
		TaskID: "task-coalesce-same", Title: "Plan", Content: "First pass", CreatedBy: "agent",
	}); err != nil {
		t.Fatalf("first plan: %v", err)
	}
	if _, err := svc.UpdatePlan(writerCtx, UpdatePlanRequest{
		TaskID: "task-coalesce-same", Content: "Second pass", CreatedBy: "agent", Mode: PlanWriteModeReplace,
	}); err != nil {
		t.Fatalf("second write: %v", err)
	}
	revisions, err := repo.ListTaskPlanRevisions(ctx, "task-coalesce-same", 0)
	if err != nil {
		t.Fatalf("list revisions: %v", err)
	}
	if len(revisions) != 1 {
		t.Fatalf("revision count = %d, want 1 (same session coalesces)", len(revisions))
	}
	if revisions[0].Content != "Second pass" {
		t.Fatalf("coalesced content = %q", revisions[0].Content)
	}
}
