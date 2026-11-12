package orchestrator

import (
	"testing"
	"time"

	"github.com/kandev/kandev/internal/task/models"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
)

// TestDeferredOptionlessMoveHandlerReusesMarkedPriorStepSession drives an
// option-less pending move through applyPendingMove and its deferred entry
// handler. The destination step's profile matches a parked session whose only
// barrier to reuse is the completion_follow_up marker, so the test fails if the
// handler ever stops overlaying explicit-move identity on the destination step:
// selection would then reject the marked session, create a fresh one, and the
// marker would survive.
func TestDeferredOptionlessMoveHandlerReusesMarkedPriorStepSession(t *testing.T) {
	sc := buildPendingMoveScenario(t)
	target := sc.stepGetter.steps[stepInProgressID]
	target.ProfileSessionStartPolicy = models.WorkflowProfileSessionStartPolicyReuse
	// No on_enter actions: this regression isolates destination routing from
	// launch behavior, which other pending-move tests cover.
	target.Events = wfmodels.StepEvents{}

	now := time.Now().UTC()
	marked := &models.TaskSession{
		ID:                "session-marked-impl",
		TaskID:            "task-1",
		AgentProfileID:    profileImpl,
		ExecutorID:        "exec-local",
		ExecutorProfileID: "ep1",
		TaskEnvironmentID: "env-1",
		State:             models.TaskSessionStateWaitingForInput,
		Metadata:          map[string]interface{}{models.SessionMetaKeyCompletionFollowUp: true},
		StartedAt:         now.Add(-time.Minute),
		UpdatedAt:         now,
	}
	if err := sc.repo.CreateTaskSession(sc.ctx, marked); err != nil {
		t.Fatalf("create marked session: %v", err)
	}
	seedExecutorRunning(t, sc.repo, marked.ID, marked.TaskID, "execution-marked-impl")

	session, err := sc.repo.GetTaskSession(sc.ctx, sc.reviewSessionID)
	if err != nil {
		t.Fatalf("load review session: %v", err)
	}
	pending, found := sc.svc.messageQueue.TakePendingMove(sc.ctx, sc.reviewSessionID)
	if !found || pending == nil {
		t.Fatalf("take pending move: found=%v", found)
	}
	if pending.EntryOptions != nil {
		t.Fatalf("pending move must be option-less, got %+v", pending.EntryOptions)
	}
	// Drop the scenario's hand-off prompt: this regression asserts routing, and
	// dispatching a prompt would start an artificial cold resume in the test.
	if _, err := sc.svc.messageQueue.PurgeSession(sc.ctx, sc.reviewSessionID); err != nil {
		t.Fatalf("purge review queue: %v", err)
	}
	if err := sc.svc.messageQueue.SetPendingMove(sc.ctx, sc.reviewSessionID, pending); err != nil {
		t.Fatalf("restore pending move: %v", err)
	}

	sc.svc.applyPendingMove(sc.ctx, "task-1", sc.reviewSessionID, session, pending)
	sc.waitForTaskStep(t, stepInProgressID, 2*time.Second)
	waitForPrimarySession(t, sc, marked.ID)

	stored, err := sc.repo.GetTaskSession(sc.ctx, marked.ID)
	if err != nil {
		t.Fatalf("load marked session: %v", err)
	}
	if models.IsCompletionFollowUpSession(stored.Metadata) {
		t.Error("adopted session must lose completion follow-up ownership")
	}
	if !stored.IsPrimary {
		t.Error("the marked prior-step session must be the primary recipient")
	}

	sessions, err := sc.repo.ListTaskSessions(sc.ctx, "task-1")
	if err != nil {
		t.Fatalf("list sessions: %v", err)
	}
	if len(sessions) != 3 {
		t.Fatalf("semantic session count = %d, want 3 (impl, review, marked); a new session means the deferred entry lost explicit-move identity", len(sessions))
	}
	for _, candidate := range sessions {
		if candidate.AgentProfileID == profileImpl && candidate.ID != sc.implSessionID && candidate.ID != marked.ID {
			t.Fatalf("unexpected new impl-profile session %q created by the deferred entry", candidate.ID)
		}
	}

	impl, err := sc.repo.GetTaskSession(sc.ctx, sc.implSessionID)
	if err != nil {
		t.Fatalf("load original impl session: %v", err)
	}
	if impl.State != models.TaskSessionStateCompleted {
		t.Errorf("original impl session state = %q, want COMPLETED (terminal sessions are never revived)", impl.State)
	}
}

// waitForPrimarySession polls until wantID is the primary session of the
// scenario task, failing the test at the deadline.
func waitForPrimarySession(t *testing.T, sc *pendingMoveScenario, wantID string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		primary, err := sc.repo.GetPrimarySessionByTaskID(sc.ctx, "task-1")
		if err == nil && primary != nil && primary.ID == wantID {
			return
		}
		if time.Now().After(deadline) {
			if primary != nil {
				t.Fatalf("primary session = %q, want %q", primary.ID, wantID)
			}
			t.Fatalf("no primary session became %q: %v", wantID, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
