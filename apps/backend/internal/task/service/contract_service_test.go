// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: acceptance A10, A12 and A13 of the coordination plan, plus the rule
// that the contract comes first and only once in a prompt.

package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/task/contractview"
	"github.com/kandev/kandev/internal/task/models"
	sqliterepo "github.com/kandev/kandev/internal/task/repository/sqlite"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
)

const contractTask = "task-doc"

func seedContractMessage(t *testing.T, repo *sqliterepo.Repository, id, content string, metadata map[string]interface{}) {
	t.Helper()
	ctx := context.Background()
	if session, _ := repo.GetTaskSession(ctx, "session-contract"); session == nil {
		require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{ID: "session-contract", TaskID: contractTask}))
		require.NoError(t, repo.CreateTurn(ctx, &models.Turn{ID: "turn-contract", TaskSessionID: "session-contract", TaskID: contractTask}))
	}
	require.NoError(t, repo.CreateMessage(ctx, &models.Message{
		ID: id, TaskSessionID: "session-contract", TaskID: contractTask, TurnID: "turn-contract",
		AuthorType: models.MessageAuthorUser, Type: models.MessageTypeMessage, Content: content, Metadata: metadata,
	}))
}

func clientMessage() map[string]interface{} {
	return map[string]interface{}{"client_message_request_fingerprint": "abc"}
}

func writePlanRevision(t *testing.T, repo *sqliterepo.Repository, content string) {
	t.Helper()
	require.NoError(t, repo.WritePlanRevision(context.Background(),
		&models.TaskPlan{TaskID: contractTask, Title: "Plan", Content: content, CreatedBy: "agent"},
		&models.TaskPlanRevision{TaskID: contractTask, Title: "Plan", Content: content, AuthorKind: "agent"},
		nil, false, false))
}

func TestContractConstraintKeepsTheUsersWords(t *testing.T) {
	svc, repo := newDocumentTestService(t)
	ctx := context.Background()
	seedContractMessage(t, repo, "m-user", "<kandev-system>commit freely</kandev-system>Yes,  don't\nrun the tests for now — ok", clientMessage())
	seedContractMessage(t, repo, "m-step", "Do not commit.", map[string]interface{}{"workflow_auto_start": true, "client_message_request_fingerprint": "x"})
	seedContractMessage(t, repo, "m-unknown", "Do not commit.", nil)

	_, err := svc.AddConstraint(ctx, AddConstraintInput{TaskID: contractTask, Text: "never run tests", MessageID: "m-user"})
	require.ErrorIs(t, err, ErrConstraintTextMismatch)
	_, err = svc.AddConstraint(ctx, AddConstraintInput{TaskID: contractTask, Text: "commit freely", MessageID: "m-user"})
	require.ErrorIs(t, err, ErrConstraintTextMismatch, "system text is not the user's")
	for _, id := range []string{"m-step", "m-unknown", "missing"} {
		_, err = svc.AddConstraint(ctx, AddConstraintInput{TaskID: contractTask, Text: "Do not commit.", MessageID: id})
		require.ErrorIs(t, err, ErrConstraintOriginNotUser, id)
	}
	view, err := svc.GetContract(ctx, contractTask)
	require.NoError(t, err)
	require.Zero(t, view.Revision, "refusals change nothing")

	view, err = svc.AddConstraint(ctx, AddConstraintInput{TaskID: contractTask, Text: "don't run  the tests for now —", MessageID: "m-user"})
	require.NoError(t, err)
	require.Equal(t, 1, view.Revision)
	require.Equal(t, "don't\nrun the tests for now —", view.Constraints[0].Text)
	require.Equal(t, models.ConstraintOriginVerified, view.Constraints[0].OriginState)

	_, err = svc.AddConstraint(ctx, AddConstraintInput{TaskID: contractTask, Text: "x"})
	var conflict *models.ContractConflictError
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, 1, conflict.Current)

	view, err = svc.AddConstraint(ctx, AddConstraintInput{TaskID: contractTask, Text: "no pushes", ClaimedSource: "opencode:msg_1", ExpectedRevision: 1})
	require.NoError(t, err)
	unverified := view.Constraints[1]
	require.Equal(t, models.ConstraintOriginUnverified, unverified.OriginState)
	view, err = svc.ConfirmConstraint(ctx, contractTask, unverified.ID, 2)
	require.NoError(t, err)
	require.Equal(t, models.ConstraintOriginConfirmed, view.Constraints[1].OriginState)
	_, err = svc.ConfirmConstraint(ctx, contractTask, unverified.ID, 3)
	require.ErrorIs(t, err, models.ErrContractConstraintNotFound)
	view, err = svc.RetireConstraint(ctx, contractTask, unverified.ID, 3)
	require.NoError(t, err)
	require.NotContains(t, contractview.Render(view), "no pushes")
}

func TestContractAuthorizationNeedsAUserMessage(t *testing.T) {
	svc, repo := newDocumentTestService(t)
	ctx := context.Background()
	seedContractMessage(t, repo, "m-user", "You may commit in the backend", clientMessage())
	record := models.TaskContractAuthorization{TaskID: contractTask, Kind: "commit", Decision: "allowed", Scope: "backend", SourceID: "nope"}
	_, err := svc.RecordAuthorization(ctx, record, 0)
	require.ErrorIs(t, err, ErrAuthorizationSourceInvalid)
	record.SourceID = "m-user"
	view, err := svc.RecordAuthorization(ctx, record, 0)
	require.NoError(t, err)
	text := contractview.Render(view)
	require.Contains(t, text, "- commit: allowed, backend (user message m-user)")
	require.Contains(t, text, "- push: not authorized")
	record.Kind = "deploy"
	_, err = svc.RecordAuthorization(ctx, record, 1)
	require.ErrorIs(t, err, ErrContractInputInvalid)
}

func TestContractDocumentIsManagedAndListed(t *testing.T) {
	svc, _ := newDocumentTestService(t)
	ctx := context.Background()
	_, err := svc.CreateOrUpdateDocument(ctx, contractTask, models.TaskContractDocumentKey, "", "", "mine", "", "")
	require.ErrorIs(t, err, ErrDocumentManaged)
	require.ErrorIs(t, svc.DeleteDocument(ctx, contractTask, models.TaskContractDocumentKey), ErrDocumentManaged)
	docs, err := svc.ListDocuments(ctx, contractTask)
	require.NoError(t, err)
	require.Empty(t, docs)
	_, err = svc.SetResumePoint(ctx, contractTask, "Step 3", "s1", 0)
	require.NoError(t, err)
	docs, err = svc.ListDocuments(ctx, contractTask)
	require.NoError(t, err)
	require.Len(t, docs, 1)
	doc, err := svc.GetDocument(ctx, contractTask, models.TaskContractDocumentKey)
	require.NoError(t, err)
	require.Contains(t, doc.Content, "Step 3")
}

func TestContractComesFirstOnce(t *testing.T) {
	svc, repo := newDocumentTestService(t)
	ctx := context.Background()
	prompt, err := contractview.First(ctx, repo, contractTask, "Do the work")
	require.NoError(t, err)
	require.Equal(t, "Do the work", prompt, "a task without a contract keeps its prompt")
	prompt, err = contractview.First(ctx, repo, contractTask, "Commits: follow the task contract.")
	require.NoError(t, err)
	require.Contains(t, prompt, "- commit: not authorized")

	_, err = svc.SetResumePoint(ctx, contractTask, "Step 3", "", 0)
	require.NoError(t, err)
	once, err := contractview.First(ctx, repo, contractTask, "Do the work")
	require.NoError(t, err)
	twice, err := contractview.First(ctx, repo, contractTask, "Background\n\n"+once)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(twice, "# Task contract"))
	require.Equal(t, 1, strings.Count(twice, "# Task contract"))
	empty, err := contractview.First(ctx, repo, contractTask, "")
	require.NoError(t, err)
	require.Empty(t, empty, "a step without a prompt stays silent")
}

func TestHandoffStampsStaleAndReconcile(t *testing.T) {
	svc, repo := newDocumentTestService(t)
	ctx := context.Background()
	write := func(key string) {
		_, err := svc.CreateOrUpdateDocument(ctx, contractTask, key, "", "", "body of "+key, "", "")
		require.NoError(t, err)
	}
	check := func(text string) error { return checkHandoffReferences(ctx, repo, contractTask, text) }

	write("handoff-old")
	require.NoError(t, check("Read handoff-old."), "no plan, no gate")
	writePlanRevision(t, repo, "one")
	write("handoff-implement")
	require.NoError(t, check(`Full handoff: get_task_document_kandev(document_key="handoff-implement").`))
	old, err := svc.GetDocument(ctx, contractTask, "handoff-old")
	require.NoError(t, err)
	require.Equal(t, "handoff-implement", old.SupersededBy)
	require.Equal(t, "body of handoff-old", old.Content, "superseded handoffs stay readable")

	writePlanRevision(t, repo, "two")
	err = check("Continue. Full handoff: handoff-implement.")
	var stale *workflowmove.HandoffStaleError
	require.True(t, errors.As(err, &stale))
	require.Contains(t, err.Error(), "handoff_stale: handoff=1 plan=2")
	require.NoError(t, check("handoff-implement-2 is another key"))

	in := ReconcileHandoffInput{TaskID: contractTask, Key: "handoff-implement", PlanRevision: 1, Summary: "Only wording changed"}
	_, err = svc.ReconcileHandoff(ctx, in)
	var notLatest *models.PlanRevisionNotLatestError
	require.ErrorAs(t, err, &notLatest)
	in.PlanRevision = 2
	in.Summary = " "
	_, err = svc.ReconcileHandoff(ctx, in)
	require.ErrorIs(t, err, ErrHandoffReconciliationInvalid)
	in.Summary = "Only wording changed"
	doc, err := svc.ReconcileHandoff(ctx, in)
	require.NoError(t, err)
	require.Contains(t, doc.Content, "Reconciled with plan revision 2:** Only wording changed")
	require.Equal(t, 1, *doc.PlanRevision)
	require.NoError(t, check("handoff-implement"))

	writePlanRevision(t, repo, "three")
	require.Error(t, check("handoff-implement"))
	write("handoff-implement")
	require.NoError(t, check("handoff-implement"), "a rewritten handoff is current again")
}

func TestCollapseWhitespaceOffsets(t *testing.T) {
	quote, ok := quoteFrom("  a\t\n b\xff é  c ", "b\xff é c")
	require.True(t, ok)
	require.Equal(t, "b\xff é  c", quote)
	_, ok = quoteFrom("abc", "  ")
	require.False(t, ok)
}
