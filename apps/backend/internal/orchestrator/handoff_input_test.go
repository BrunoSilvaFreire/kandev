package orchestrator

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/task/models"
	sqliterepo "github.com/kandev/kandev/internal/task/repository/sqlite"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedHandoffMessage(t *testing.T, repo *sqliterepo.Repository, taskID, sessionID, turnID, content string, author models.MessageAuthorType) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	require.NoError(t, repo.CreateTurn(ctx, &models.Turn{ID: turnID, TaskSessionID: sessionID, TaskID: taskID, StartedAt: now}))
	require.NoError(t, repo.CreateMessage(ctx, &models.Message{
		ID:            turnID + "-msg",
		TaskSessionID: sessionID,
		TaskID:        taskID,
		TurnID:        turnID,
		AuthorType:    author,
		Content:       content,
		Type:          models.MessageTypeMessage,
		CreatedAt:     now,
		UpdatedAt:     now,
	}))
}

// seedSecondarySession adds one more session to a task that seedTaskAndSession
// already created.
func seedSecondarySession(t *testing.T, repo *sqliterepo.Repository, taskID, sessionID string, state models.TaskSessionState) {
	t.Helper()
	now := time.Now().UTC()
	require.NoError(t, repo.CreateTaskSession(context.Background(), &models.TaskSession{
		ID:        sessionID,
		TaskID:    taskID,
		State:     state,
		StartedAt: now,
		UpdatedAt: now,
	}))
}

func TestHandoffRequestNormalize(t *testing.T) {
	req := HandoffRequest{
		Instructions:       "  do it  ",
		AttachedSessionIDs: []string{" a ", "b"},
		Discovery:          "  ",
	}.normalize()
	assert.Equal(t, "do it", req.Instructions)
	assert.Equal(t, []string{"a", "b"}, req.AttachedSessionIDs)
	assert.Equal(t, workflowmove.HandoffDiscoveryNone, req.Discovery)
	assert.False(t, req.isEmpty())

	assert.True(t, HandoffRequest{}.isEmpty())
}

func TestTailTruncate(t *testing.T) {
	assert.Equal(t, "abcdef", tailTruncate("abcdef", 10))
	truncated := tailTruncate("abcdefghij", 4)
	assert.True(t, strings.HasSuffix(truncated, "ghij"))
	assert.Contains(t, truncated, "6 earlier characters truncated")
}

func TestValidateHandoffRequestShape(t *testing.T) {
	fourAttachments := []string{"a", "b", "c", "d"}
	cases := []struct {
		name       string
		discovery  string
		attached   []string
		source     string
		wantReason string
	}{
		{name: "valid none", discovery: "", attached: nil, source: "s1"},
		{name: "unknown discovery", discovery: "galaxy", source: "s1", wantReason: workflowmove.HandoffInvalidUnknownDiscovery},
		{name: "too many attachments", discovery: "none", attached: fourAttachments, source: "s1", wantReason: workflowmove.HandoffInvalidTooManyAttachments},
		{name: "duplicate attachment", discovery: "none", attached: []string{"a", "a"}, source: "s1", wantReason: workflowmove.HandoffInvalidDuplicateAttachment},
		{name: "source attached", discovery: "none", attached: []string{"s1"}, source: "s1", wantReason: workflowmove.HandoffInvalidSourceAttached},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := workflowmove.ValidateHandoffRequestShape(tc.discovery, tc.attached, tc.source)
			if tc.wantReason == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, workflowmove.ErrInvalidHandoffRequest)
			var shapeErr workflowmove.HandoffRequestError
			require.ErrorAs(t, err, &shapeErr)
			assert.Equal(t, tc.wantReason, shapeErr.Reason)
		})
	}
}

func TestBuildHandoffExtractionInput_EmptyRequestUsesSourceHeading(t *testing.T) {
	repo := setupTestRepo(t)
	svc := createTestService(repo, newMockStepGetter(), newMockTaskRepo())
	ctx := context.Background()
	seedTaskAndSession(t, repo, "task1", "session1", models.TaskSessionStateWaitingForInput)
	seedHandoffMessage(t, repo, "task1", "session1", "turn1", "Hello world", models.MessageAuthorUser)

	session, err := repo.GetTaskSession(ctx, "session1")
	require.NoError(t, err)
	input, err := svc.buildHandoffExtractionInput(ctx, session, HandoffRequest{})
	require.NoError(t, err)
	assert.Equal(t, "## Source conversation\nUser: Hello world", input)
}

func TestBuildHandoffExtractionInput_IncludesUserInstructions(t *testing.T) {
	repo := setupTestRepo(t)
	svc := createTestService(repo, newMockStepGetter(), newMockTaskRepo())
	ctx := context.Background()
	seedTaskAndSession(t, repo, "task1", "session1", models.TaskSessionStateWaitingForInput)
	seedHandoffMessage(t, repo, "task1", "session1", "turn1", "Source facts", models.MessageAuthorUser)
	session, err := repo.GetTaskSession(ctx, "session1")
	require.NoError(t, err)

	input, err := svc.buildHandoffExtractionInput(ctx, session, HandoffRequest{Instructions: "  focus on remaining tests  "})
	require.NoError(t, err)
	assert.Contains(t, input, "## User instructions for extraction\nfocus on remaining tests")
}

func TestBuildHandoffExtractionInput_AttachedAndDiscovery(t *testing.T) {
	repo := setupTestRepo(t)
	svc := createTestService(repo, newMockStepGetter(), newMockTaskRepo())
	ctx := context.Background()
	seedTaskAndSession(t, repo, "task1", "session1", models.TaskSessionStateWaitingForInput)
	seedSecondarySession(t, repo, "task1", "session2", models.TaskSessionStateRunning)
	seedHandoffMessage(t, repo, "task1", "session1", "turn1", "source text", models.MessageAuthorUser)
	seedHandoffMessage(t, repo, "task1", "session2", "turn2", "attached text", models.MessageAuthorAgent)
	svc.SetHandoffDiscoveryProvider(fakeHandoffDiscovery{
		documents: []HandoffDocumentRef{{Key: "plan", Title: "Plan"}},
		related: []HandoffRelatedTaskDiscovery{
			{ID: "task-rel", Title: "Related", State: "in_progress", Documents: []HandoffDocumentRef{{Key: "spike", Title: "Spike"}}},
		},
	})

	session, err := repo.GetTaskSession(ctx, "session1")
	require.NoError(t, err)
	req := HandoffRequest{AttachedSessionIDs: []string{"session2"}, Discovery: "related"}
	input, err := svc.buildHandoffExtractionInput(ctx, session, req)
	require.NoError(t, err)
	assert.Contains(t, input, "## Source conversation\nUser: source text")
	assert.Contains(t, input, "## Attached by user")
	assert.Contains(t, input, "### Session 2")
	assert.NotContains(t, input, "session2", "session IDs are keys, not extraction prose")
	assert.Contains(t, input, "Agent: attached text")
	assert.Contains(t, input, "## Discovery material")
	assert.Contains(t, input, "- plan: Plan")
	assert.Contains(t, input, `Related task "Related" (task-rel) [in_progress]`)
	assert.Contains(t, input, "- spike: Spike")
}

func TestValidateHandoffRequest_RejectsCrossTaskAttachment(t *testing.T) {
	repo := setupTestRepo(t)
	svc := createTestService(repo, newMockStepGetter(), newMockTaskRepo())
	ctx := context.Background()
	seedTaskAndSession(t, repo, "task1", "session1", models.TaskSessionStateWaitingForInput)
	seedTaskAndSession(t, repo, "task2", "session-other", models.TaskSessionStateWaitingForInput)

	session, err := repo.GetTaskSession(ctx, "session1")
	require.NoError(t, err)
	err = svc.validateHandoffRequest(ctx, session, HandoffRequest{AttachedSessionIDs: []string{"session-other"}})
	require.ErrorIs(t, err, ErrInvalidHandoffRequest)
	var shapeErr workflowmove.HandoffRequestError
	require.ErrorAs(t, err, &shapeErr)
	assert.Equal(t, workflowmove.HandoffInvalidAttachmentOtherTask, shapeErr.Reason)

	seedSecondarySession(t, repo, "task1", "session-same", models.TaskSessionStateWaitingForInput)
	require.NoError(t, svc.validateHandoffRequest(ctx, session, HandoffRequest{AttachedSessionIDs: []string{"session-same"}}),
		"a non-source session of the same task is attachable")
}

func TestDraftHandoff_NoResetNoPrompt(t *testing.T) {
	repo := setupTestRepo(t)
	agentMgr := &mockAgentManager{isAgentRunning: true, repoForExecutionLookup: repo}
	svc := createTestServiceWithAgent(repo, newMockStepGetter(), newMockTaskRepo(), agentMgr)
	ctx := context.Background()
	seedTaskAndSession(t, repo, "task1", "session-draft", models.TaskSessionStateWaitingForInput)
	seedHandoffMessage(t, repo, "task1", "session-draft", "turn1", "Draft me", models.MessageAuthorUser)
	svc.SetSessionlessUtilityRunner(func(context.Context, string, string) (string, error) {
		return "Extracted facts", nil
	})

	result, err := svc.DraftHandoff(ctx, "session-draft", HandoffRequest{Instructions: "proceed"})
	require.NoError(t, err)
	assert.Equal(t, "Extracted facts", result.Handoff)
	assert.Equal(t, "Extracted facts\n\n## Additional instructions\n\nproceed", result.Prompt)
	assert.Empty(t, agentMgr.restartProcessCalls, "a draft must not reset any context")
}

func TestDraftHandoff_InvalidRequestRejected(t *testing.T) {
	repo := setupTestRepo(t)
	svc := createTestService(repo, newMockStepGetter(), newMockTaskRepo())
	ctx := context.Background()
	seedTaskAndSession(t, repo, "task1", "session-bad", models.TaskSessionStateWaitingForInput)

	_, err := svc.DraftHandoff(ctx, "session-bad", HandoffRequest{Discovery: "galaxy"})
	require.ErrorIs(t, err, ErrInvalidHandoffRequest)
}

type fakeHandoffDiscovery struct {
	documents []HandoffDocumentRef
	related   []HandoffRelatedTaskDiscovery
}

func (f fakeHandoffDiscovery) TaskDocuments(context.Context, string) ([]HandoffDocumentRef, error) {
	return f.documents, nil
}

func (f fakeHandoffDiscovery) RelatedTasks(context.Context, string, string) ([]HandoffRelatedTaskDiscovery, error) {
	return f.related, nil
}

var _ HandoffDiscoveryProvider = fakeHandoffDiscovery{}
