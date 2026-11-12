package handlers

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/task/models"
)

// TestTaskHealthPendingQuestions_FiltersByTaskInQuery pins B3: the task
// predicate is part of the bundle query, not a post-query filter over a
// workspace page.
func TestTaskHealthPendingQuestions_FiltersByTaskInQuery(t *testing.T) {
	svc, _ := newTestTaskService(t)
	lister := &recordingBundleLister{
		page: &models.ClarificationBundlePage{
			Bundles: []models.ClarificationBundleSummary{
				{PendingID: "pending-1", SessionID: "sess-1", TaskID: "task-1", CreatedAt: time.Now().UTC()},
			},
		},
		msgs: map[string][]*models.Message{"pending-1": {{ID: "m1"}, {ID: "m2"}}},
	}
	handler := &Handlers{taskSvc: svc, clarificationBundles: lister, logger: testLogger(t)}

	views, count, truncated := handler.taskHealthPendingQuestions(
		context.Background(),
		&models.Task{ID: "task-1", WorkspaceID: "ws-1"},
	)

	require.Equal(t, "task-1", lister.gotOpts.TaskID, "the task predicate must be part of the query")
	assert.Equal(t, 1, count)
	assert.False(t, truncated)
	require.Len(t, views, 1)
	assert.Equal(t, "pending-1", views[0].PendingID)
	assert.Equal(t, 2, views[0].QuestionCount)
}

// TestTaskHealthPendingQuestions_ReportsTruncation pins that a bounded page
// signals truncation instead of silently undercounting.
func TestTaskHealthPendingQuestions_ReportsTruncation(t *testing.T) {
	svc, _ := newTestTaskService(t)
	lister := &recordingBundleLister{
		page: &models.ClarificationBundlePage{
			Bundles: []models.ClarificationBundleSummary{
				{PendingID: "pending-1", SessionID: "sess-1", TaskID: "task-1", CreatedAt: time.Now().UTC()},
			},
			HasMore: true,
		},
		msgs: map[string][]*models.Message{"pending-1": {{ID: "m1"}}},
	}
	handler := &Handlers{taskSvc: svc, clarificationBundles: lister, logger: testLogger(t)}

	_, count, truncated := handler.taskHealthPendingQuestions(
		context.Background(),
		&models.Task{ID: "task-1", WorkspaceID: "ws-1"},
	)

	assert.Equal(t, 1, count)
	assert.True(t, truncated)
}
