package sqlite

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	dynamicruntime "github.com/kandev/kandev/internal/agent/runtime/dynamic"
	"github.com/kandev/kandev/internal/agent/selection"
	"github.com/kandev/kandev/internal/task/models"
)

func TestRouteDecisionCommitsRoundRobinStateAtomically(t *testing.T) {
	repo := newRepoForSessionTests(t)
	ctx := context.Background()
	for _, id := range []string{"task-selection-a", "task-selection-b"} {
		if err := repo.CreateTask(ctx, &models.Task{ID: id, Title: id}); err != nil {
			t.Fatalf("create task: %v", err)
		}
		if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: "session-" + id, TaskID: id, State: models.TaskSessionStateStarting}); err != nil {
			t.Fatalf("create session: %v", err)
		}
	}
	now := time.Now().UTC()
	decision := dynamicruntime.RouteDecision{
		SessionID: "session-task-selection-a", LogicalProfileID: "dynamic-a", ExecutionProfileID: "candidate-b",
		Generation: 1, ProfileVersion: 1, Reason: selection.ReasonRoundRobin,
		SelectionProfileID: "dynamic-source", SelectionStrategy: selection.StrategyRoundRobin,
		SelectionRevision: 0, SelectionPosition: 1,
	}
	state := dynamicruntime.RouteState{SessionID: decision.SessionID, LogicalProfileID: decision.LogicalProfileID, ExecutionProfileID: decision.ExecutionProfileID, Generation: 1, ProfileVersion: 1, Status: "starting", UpdatedAt: now}
	if err := repo.RecordRouteDecision(ctx, decision, state); err != nil {
		t.Fatalf("record first decision: %v", err)
	}
	projected, err := repo.LoadRouteState(ctx, decision.SessionID)
	if err != nil {
		t.Fatalf("load route state projection: %v", err)
	}
	if projected == nil || projected.SelectionProfileID != "dynamic-source" || projected.SelectionStrategy != selection.StrategyRoundRobin || projected.SelectionReason != selection.ReasonRoundRobin {
		t.Fatalf("route state selection provenance = %#v", projected)
	}
	loaded, err := repo.LoadSelectionState(ctx, "dynamic-source", now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("load selection state: %v", err)
	}
	if loaded.Revision != 1 || loaded.LastCandidateID != "candidate-b" || loaded.LastCandidatePos != 1 {
		t.Fatalf("selection state = %#v", loaded)
	}

	stale := decision
	stale.SessionID = "session-task-selection-b"
	stale.ExecutionProfileID = "candidate-a"
	stale.SelectionPosition = 0
	staleState := dynamicruntime.RouteState{SessionID: stale.SessionID, LogicalProfileID: stale.LogicalProfileID, ExecutionProfileID: stale.ExecutionProfileID, Generation: 1, ProfileVersion: 1, Status: "starting", UpdatedAt: now}
	if err := repo.RecordRouteDecision(ctx, stale, staleState); !errors.Is(err, dynamicruntime.ErrStaleSelectionState) {
		t.Fatalf("stale selection commit error = %v", err)
	}
	if route, err := repo.LoadRouteState(ctx, stale.SessionID); err != nil || route != nil {
		t.Fatalf("stale route generation was not rolled back: route=%#v err=%v", route, err)
	}
	if attempts, err := repo.ListRouteAttempts(ctx, stale.SessionID); err != nil || len(attempts) != 0 {
		t.Fatalf("stale route attempt persisted: attempts=%#v err=%v", attempts, err)
	}
}

type selectionReadBarrier struct {
	*Repository
	mu      sync.Mutex
	reads   int
	ready   chan struct{}
	release chan struct{}
}

func (b *selectionReadBarrier) LoadSelectionState(ctx context.Context, profileID string, since time.Time) (selection.StrategyState, error) {
	state, err := b.Repository.LoadSelectionState(ctx, profileID, since)
	if err != nil {
		return state, err
	}
	b.mu.Lock()
	b.reads++
	wait := b.reads <= 2
	b.mu.Unlock()
	if wait {
		b.ready <- struct{}{}
		<-b.release
	}
	return state, nil
}

func TestConcurrentEnginesRetryStaleRoundRobinState(t *testing.T) {
	repo := newRepoForSessionTests(t)
	ctx := context.Background()
	for _, id := range []string{"task-rr-a", "task-rr-b"} {
		if err := repo.CreateTask(ctx, &models.Task{ID: id, Title: id}); err != nil {
			t.Fatalf("create task: %v", err)
		}
		if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: "session-" + id, TaskID: id, State: models.TaskSessionStateStarting}); err != nil {
			t.Fatalf("create session: %v", err)
		}
	}
	store := &selectionReadBarrier{Repository: repo, ready: make(chan struct{}, 2), release: make(chan struct{})}
	profile := dynamicruntime.Profile{ID: "logical-rr", SelectionProfileID: "source-rr", Strategy: selection.StrategyRoundRobin, Version: 1, Candidates: []dynamicruntime.Candidate{
		{ID: "candidate-a", Enabled: true, Position: 0}, {ID: "candidate-b", Enabled: true, Position: 1},
	}}
	results := make(chan dynamicruntime.RouteDecision, 2)
	errorsOut := make(chan error, 2)
	for _, sessionID := range []string{"session-task-rr-a", "session-task-rr-b"} {
		engine := dynamicruntime.NewEngine(dynamicruntime.WithPersistence(store), dynamicruntime.WithStateLoader(store))
		go func(id string) {
			decision, err := engine.SelectContext(ctx, id, profile, 0, "")
			results <- decision
			errorsOut <- err
		}(sessionID)
	}
	<-store.ready
	<-store.ready
	close(store.release)
	chosen := map[string]bool{}
	for range 2 {
		if err := <-errorsOut; err != nil {
			t.Fatalf("select route: %v", err)
		}
		decision := <-results
		chosen[decision.ExecutionProfileID] = true
	}
	if len(chosen) != 2 {
		t.Fatalf("concurrent selections consumed the same rotation slot: %#v", chosen)
	}
}

func TestDeleteDynamicProfileSelectionStateRemovesCursorAndUsage(t *testing.T) {
	repo := newRepoForSessionTests(t)
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := repo.db.ExecContext(ctx, `
		INSERT INTO dynamic_profile_selection_state
			(profile_id, revision, last_candidate_id, last_candidate_position)
		VALUES ('dynamic-deleted', 7, 'candidate-a', 0);
		INSERT INTO dynamic_profile_selection_usage (id, profile_id, candidate_id, selected_at)
		VALUES ('usage-1', 'dynamic-deleted', 'candidate-a', ?),
		       ('usage-2', 'dynamic-deleted', 'candidate-b', ?)
	`, now, now); err != nil {
		t.Fatalf("seed selection state: %v", err)
	}

	if err := repo.DeleteDynamicProfileSelectionState(ctx, "dynamic-deleted"); err != nil {
		t.Fatalf("delete selection state: %v", err)
	}
	state, err := repo.LoadSelectionState(ctx, "dynamic-deleted", now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("load deleted selection state: %v", err)
	}
	if state.Revision != 0 || state.LastCandidateID != "" || state.LastCandidatePos != -1 || len(state.UsageCounts) != 0 {
		t.Fatalf("selection state survived profile deletion: %#v", state)
	}
}

func TestWeightedRouteDecisionChargesUsageOnceAndExpiresIt(t *testing.T) {
	repo := newRepoForSessionTests(t)
	ctx := context.Background()
	if err := repo.CreateTask(ctx, &models.Task{ID: "task-weighted", Title: "weighted"}); err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: "session-weighted", TaskID: "task-weighted", State: models.TaskSessionStateStarting}); err != nil {
		t.Fatalf("create session: %v", err)
	}
	now := time.Now().UTC()
	decision := dynamicruntime.RouteDecision{
		SessionID: "session-weighted", LogicalProfileID: "dynamic-weighted", ExecutionProfileID: "candidate-weighted",
		Generation: 1, ProfileVersion: 1, Reason: selection.ReasonWeighted,
		SelectionProfileID: "dynamic-weighted", SelectionStrategy: selection.StrategyWeighted,
		SelectionRevision: 0, SelectionPosition: 0,
	}
	state := dynamicruntime.RouteState{SessionID: decision.SessionID, LogicalProfileID: decision.LogicalProfileID, ExecutionProfileID: decision.ExecutionProfileID, Generation: 1, ProfileVersion: 1, Status: "starting", UpdatedAt: now}
	if err := repo.RecordRouteDecision(ctx, decision, state); err != nil {
		t.Fatalf("record weighted decision: %v", err)
	}
	loaded, err := repo.LoadSelectionState(ctx, "dynamic-weighted", now.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("load weighted state: %v", err)
	}
	if loaded.Revision != 1 || loaded.UsageCounts["candidate-weighted"] != 1 {
		t.Fatalf("weighted usage = %#v", loaded)
	}
	if expired, err := repo.LoadSelectionState(ctx, "dynamic-weighted", now.Add(time.Minute)); err != nil || len(expired.UsageCounts) != 0 {
		t.Fatalf("expired usage = %#v err=%v", expired, err)
	}
}
