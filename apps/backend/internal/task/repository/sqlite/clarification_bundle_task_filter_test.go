package sqlite

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestListUnresolvedClarificationBundles_TaskIDPredicateSurvivesCrowdedPage
// pins B3: with more than a page of other-task bundles ahead of the target
// task's bundle, the TaskID predicate still returns the target's bundle. The
// predicate is applied inside the query, so a task's own questions are never
// crowded out of the page.
func TestListUnresolvedClarificationBundles_TaskIDPredicateSurvivesCrowdedPage(t *testing.T) {
	repo := newRepoForSessionTests(t)
	ctx := context.Background()
	now := time.Now().UTC()

	seedBundleTask(t, repo, "task-crowd", "")
	for i := 0; i < 60; i++ {
		suffix := fmt.Sprintf("%02d", i)
		sessionID := "sess-crowd-" + suffix
		seedBundleSession(t, repo, sessionID, "task-crowd")
		seedBundleTurn(t, repo, "turn-crowd-"+suffix, sessionID, "task-crowd")
		// Earlier than the target's bundle so all 60 sort ahead of it.
		insertClarificationMessage(t, repo, "msg-crowd-"+suffix, sessionID, "task-crowd", "turn-crowd-"+suffix,
			"pending-crowd-"+suffix, "q1", "pending", 0, now.Add(-time.Duration(60-i)*time.Minute))
	}

	seedBundleTask(t, repo, "task-target", "")
	seedBundleSession(t, repo, "sess-target", "task-target")
	seedBundleTurn(t, repo, "turn-target", "sess-target", "task-target")
	insertClarificationMessage(t, repo, "msg-target", "sess-target", "task-target", "turn-target", "pending-target", "q1", "pending", 0, now)

	opts := unscopedOpts(50)
	opts.TaskID = "task-target"
	page, err := repo.ListUnresolvedClarificationBundles(ctx, opts)
	if err != nil {
		t.Fatalf("ListUnresolvedClarificationBundles: %v", err)
	}
	if len(page.Bundles) != 1 || page.Bundles[0].PendingID != "pending-target" {
		t.Fatalf("bundles = %+v, want exactly pending-target", page.Bundles)
	}
	if page.HasMore {
		t.Fatalf("HasMore = true, want false")
	}
}
