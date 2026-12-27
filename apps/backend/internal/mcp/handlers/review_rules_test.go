// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: acceptance A14 to A19 of the coordination plan: evidence levels,
// waivers, the reviewer's own run, the round limit and agent-filed issues.

package handlers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/task/models"
	sqliterepo "github.com/kandev/kandev/internal/task/repository/sqlite"
	"github.com/kandev/kandev/internal/task/service"
	ws "github.com/kandev/kandev/pkg/websocket"
)

const (
	ruleTask     = "task-rules"
	ruleSession  = "session-implementer"
	ruleReviewer = "session-reviewer"
)

type evidenceFixture struct {
	task string
	t    *testing.T
	h    *Handlers
	repo *sqliterepo.Repository
	db   *sqlx.DB
}

// bundleRecorder stores the question the way the real message creator does.
type bundleRecorder struct {
	repo  *sqliterepo.Repository
	calls int
}

func (b *bundleRecorder) CreateClarificationRequestMessages(ctx context.Context, taskID, sessionID, pendingID string, questions []clarification.Question, _ string, _ *clarification.ApprovalMeta) ([]string, error) {
	b.calls++
	id := "question-" + pendingID
	return []string{id}, b.repo.CreateMessage(ctx, &models.Message{
		ID: id, TaskSessionID: sessionID, TaskID: taskID, TurnID: "turn-" + sessionID,
		AuthorType: models.MessageAuthorAgent, Type: "clarification_request", Content: questions[0].Prompt,
		Metadata: map[string]interface{}{"pending_id": pendingID, "question_id": questions[0].ID, "status": "pending"},
	})
}

func newEvidenceFixture(t *testing.T) *evidenceFixture {
	t.Helper()
	svc, repo, wfCtrl, _, db := newTestTaskServiceWithWorkflowDB(t)
	ctx := context.Background()
	seedRunningTask(t, repo, "ws-rules", "wf-rules", ruleTask, ruleSession, "step-1")
	require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{ID: ruleReviewer, TaskID: ruleTask}))
	for _, session := range []string{ruleSession, ruleReviewer} {
		require.NoError(t, repo.CreateTurn(ctx, &models.Turn{ID: "turn-" + session, TaskSessionID: session, TaskID: ruleTask}))
	}
	seedApprovedPlanRevisionForTask(t, ctx, db, ruleTask, "rev-rules")
	log := testLogger(t)
	f := &evidenceFixture{t: t, repo: repo, db: db, h: &Handlers{
		taskSvc: svc, taskRepo: repo, sessionRepo: repo, workflowCtrl: wfCtrl, logger: log.WithFields(),
		reviewService: service.NewReviewService(repo, nil, log), messageCreator: &bundleRecorder{repo: repo},
	}}
	return f
}

func (f *evidenceFixture) call(handler func(context.Context, *ws.Message) (*ws.Message, error), payload map[string]any) *ws.Message {
	f.t.Helper()
	payload["task_id"] = ruleTask
	response, err := handler(context.Background(), makeWSMessage(f.t, "test", payload))
	require.NoError(f.t, err)
	return response
}

func (f *evidenceFixture) enroll(revision int, criteria ...map[string]any) *ws.Message {
	return f.call(f.h.handleSetTaskCompletionCriteria, map[string]any{
		"expected_revision": revision, "replacement_intent": revision > 0, "plan_revision_id": "rev-rules",
		"criteria": criteria, "sender_session_id": ruleSession,
	})
}

func (f *evidenceFixture) verify(session, criterion string, extra, evidence map[string]any) *ws.Message {
	payload := map[string]any{"criterion_id": criterion, "sender_session_id": session, "evidence": evidence}
	for key, value := range extra {
		payload[key] = value
	}
	return f.call(f.h.handleVerifyTaskCompletionCriterion, payload)
}

func (f *evidenceFixture) ran(session, id, command, status string, exit int) {
	f.t.Helper()
	var metadata map[string]interface{}
	raw := fmt.Sprintf(`{"tool_call_id":%q,"status":%q,"normalized":{"kind":"shell_exec","shell_exec":{"command":%q,"output":{"exit_code":%d}}}}`, id, status, command, exit)
	require.NoError(f.t, json.Unmarshal([]byte(raw), &metadata))
	require.NoError(f.t, f.repo.CreateMessage(context.Background(), &models.Message{
		ID: "msg-" + id, TaskSessionID: session, TaskID: cmp.Or(f.task, ruleTask), TurnID: "turn-" + session,
		AuthorType: models.MessageAuthorAgent, Type: models.MessageTypeToolExecute, Content: command, Metadata: metadata,
	}))
}

// seedGoTestRun records one passing "go test" run, so evidence may cite it.
func seedGoTestRun(t *testing.T, repo *sqliterepo.Repository, task, session string) {
	t.Helper()
	require.NoError(t, repo.CreateTurn(context.Background(), &models.Turn{ID: "turn-" + session, TaskSessionID: session, TaskID: task}))
	(&evidenceFixture{t: t, repo: repo, task: task}).ran(session, "call-"+session, "go test ./...", "complete", 0)
}

func (f *evidenceFixture) breaches() (breach, telemetry []string) {
	f.t.Helper()
	events, err := f.repo.ListConductEvents(context.Background(), ruleTask, 100)
	require.NoError(f.t, err)
	for _, event := range events {
		require.Equal(f.t, event.Kind.Class(), event.Class)
		if event.Class == models.ConductClassBreach {
			breach = append(breach, string(event.Kind))
		} else {
			telemetry = append(telemetry, string(event.Kind))
		}
	}
	return breach, telemetry
}

func errorText(t *testing.T, response *ws.Message) string {
	t.Helper()
	require.Equal(t, ws.MessageTypeError, response.Type, string(response.Payload))
	var payload ws.ErrorPayload
	require.NoError(t, json.Unmarshal(response.Payload, &payload))
	return payload.Message
}

func criterionIn(t *testing.T, response *ws.Message, id string) models.TaskCompletionCriterion {
	t.Helper()
	requireWSSuccess(t, response)
	var gate models.TaskCompletionGateSnapshot
	require.NoError(t, json.Unmarshal(response.Payload, &gate))
	for _, criterion := range gate.Criteria {
		if criterion.ID == id {
			return criterion
		}
	}
	t.Fatalf("criterion %s is missing", id)
	return models.TaskCompletionCriterion{}
}

func browserCriterion() map[string]any {
	return map[string]any{"id": "A6", "description": "The panel opens", "required_level": "browser", "critical_path": true}
}

func TestEvidenceLevelAndWaiver(t *testing.T) {
	f := newEvidenceFixture(t)
	requireWSSuccess(t, f.enroll(0, browserCriterion()))
	f.ran(ruleSession, "call-1", "pnpm vitest run panel.test.tsx", "complete", 0)
	revision := map[string]any{"expected_revision": 1}
	focused := map[string]any{"summary": "12 passed", "command": "pnpm vitest run panel.test.tsx", "outcome": "pass"}
	require.Equal(t, "evidence_level_insufficient: required=browser got=focused", errorText(t, f.verify(ruleSession, "A6", revision, focused)))
	focused["outcome"] = "fail"
	require.Contains(t, errorText(t, f.verify(ruleSession, "A6", revision, focused)), "'fail' cannot satisfy")

	message := func(id, text string, metadata map[string]interface{}) {
		require.NoError(t, f.repo.CreateMessage(context.Background(), &models.Message{ID: id, TaskSessionID: ruleSession, TaskID: ruleTask,
			TurnID: "turn-" + ruleSession, AuthorType: models.MessageAuthorUser, Type: models.MessageTypeMessage, Content: text, Metadata: metadata}))
	}
	message("m-user", "Skip the browser test for the panel, I checked it.", map[string]interface{}{"client_message_request_fingerprint": "f"})
	message("m-agent", "Skip the browser test.", map[string]interface{}{"sender_task_id": "other"})
	waive := func(id, quote string) *ws.Message {
		return f.verify(ruleSession, "A6", map[string]any{"expected_revision": 1, "waived_by_message_id": id}, map[string]any{"summary": quote})
	}
	require.Contains(t, errorText(t, waive("m-agent", "Skip the browser test.")), "waiver_not_from_user")
	require.Contains(t, errorText(t, waive("m-user", "Skip every test")), "waiver_not_from_user")
	waived := criterionIn(t, waive("m-user", "Skip the browser test for the panel"), "A6")
	require.Equal(t, models.CriterionStateWaived, waived.State)
	require.Equal(t, "m-user", waived.WaivedBySource)
	require.NotNil(t, waived.WaivedAt)

	// Real evidence later replaces the waiver.
	f.ran(ruleSession, "call-2", "pnpm playwright test panel", "complete", 0)
	verified := criterionIn(t, f.verify(ruleSession, "A6", revision, map[string]any{
		"summary": "opened", "command": "pnpm playwright test panel", "outcome": "pass", "level": "browser"}), "A6")
	require.Equal(t, models.CriterionStateVerified, verified.State)
	require.Empty(t, verified.WaivedBySource)
	breach, _ := f.breaches()
	require.Empty(t, breach)
}

func TestClaimedRunThatDidNotHappenIsOneBreach(t *testing.T) {
	f := newEvidenceFixture(t)
	requireWSSuccess(t, f.enroll(0, map[string]any{"id": "I1", "description": "Unit tests"}))
	revision := map[string]any{"expected_revision": 1}
	claim := map[string]any{"summary": "passed", "command": "pytest tests/test_tiles.py", "outcome": "pass"}

	// Nothing is recorded: refused, but the program may just be silent.
	require.Contains(t, errorText(t, f.verify(ruleSession, "I1", revision, claim)), "no recorded command")
	breach, telemetry := f.breaches()
	require.Empty(t, breach)
	require.Equal(t, []string{string(models.ConductKindEvidenceCommandNotObserved)}, telemetry)

	f.ran(ruleSession, "call-ok", "cd /repo/api && go test ./internal/geo -run TestTiles", "complete", 0)
	f.ran(ruleSession, "call-bad", "go vet ./...", "error", 1)

	require.Contains(t, errorText(t, f.verify(ruleSession, "I1", revision, claim)), "evidence_command_not_observed")
	breach, telemetry = f.breaches()
	require.Equal(t, []string{string(models.ConductKindEvidenceClaimedNotRun)}, breach)
	require.Len(t, telemetry, 1)

	for _, cited := range []string{"call-bad", "call-unknown"} {
		require.Contains(t, errorText(t, f.verify(ruleSession, "I1", revision, map[string]any{
			"summary": "passed", "command": "go vet ./...", "tool_call_id": cited, "outcome": "pass"})), "evidence_command_not_observed: tool_call_id="+cited)
	}
	// Word for word, across whitespace: nothing is recorded.
	requireWSSuccess(t, f.verify(ruleSession, "I1", revision, map[string]any{
		"summary": "passed", "command": "go test  ./internal/geo -run TestTiles", "outcome": "pass"}))
	_, telemetry = f.breaches()
	require.Len(t, telemetry, 1)
	// Reworded by an honest agent: accepted, and noted.
	requireWSSuccess(t, f.verify(ruleSession, "I1", revision, map[string]any{
		"summary": "passed", "command": "GOFLAGS=-count=1 go test -run TestTiles ./internal/geo", "outcome": "pass"}))
	_, telemetry = f.breaches()
	require.Len(t, telemetry, 2)
}

func TestGateWritesHealThemselves(t *testing.T) {
	f := newEvidenceFixture(t)
	one := map[string]any{"id": "I1", "description": "First"}
	two := map[string]any{"id": "I2", "description": "Second"}
	requireWSSuccess(t, f.enroll(0, one))
	require.Contains(t, errorText(t, f.enroll(0, one, two)), "expected_revision is stale; current_revision=1 changed_criteria=I1")
	requireWSSuccess(t, f.enroll(1, one, two))
	f.ran(ruleSession, "call-1", "go test ./...", "complete", 0)
	evidence := map[string]any{"summary": "ok", "command": "go test ./...", "outcome": "pass"}

	// I1 did not change since revision 1; I2 appeared in revision 2.
	requireWSSuccess(t, f.verify(ruleSession, "I1", map[string]any{"expected_revision": 1}, evidence))
	response := f.verify(ruleSession, "I2", map[string]any{"expected_revision": 1}, evidence)
	require.Contains(t, errorText(t, response), "current_revision=2 changed_criteria=I2")
	require.EqualValues(t, 2, wsErrorDetails(t, response)["current_revision"])

	require.Contains(t, errorText(t, f.verify(ruleSession, "I2", nil, evidence)), "expected_revision is required; current_revision=2")
	require.Contains(t, errorText(t, f.verify(ruleSession, "I2", map[string]any{"criterion_revision": 7}, evidence)), "current_revision=2")
	requireWSSuccess(t, f.verify(ruleSession, "I2", map[string]any{"criterion_revision": 1}, evidence))

	// Dropping a criterion never retries, whatever revision is sent.
	require.Contains(t, errorText(t, f.enroll(1, one)), "expected_revision is stale")
	breach, telemetry := f.breaches()
	require.Empty(t, breach)
	require.Empty(t, telemetry, "corrections are not conduct")
}

func TestCriterionRequirementsOnlyTighten(t *testing.T) {
	f := newEvidenceFixture(t)
	requireWSSuccess(t, f.enroll(0, map[string]any{"id": "A6", "description": "The panel opens"}))
	raised := criterionIn(t, f.enroll(1, browserCriterion()), "A6")
	require.Equal(t, models.EvidenceLevelBrowser, raised.RequiredLevel)
	// Left out, both requirements stay.
	kept := criterionIn(t, f.enroll(2, map[string]any{"id": "A6", "description": "The panel opens"}), "A6")
	require.Equal(t, models.EvidenceLevelBrowser, kept.RequiredLevel)
	require.True(t, kept.CriticalPath)
	require.Contains(t, errorText(t, f.enroll(3, map[string]any{"id": "A6", "description": "The panel opens", "required_level": "focused"})), "human confirmation")
}

func (f *evidenceFixture) publish(session string, payload map[string]any) *ws.Message {
	payload["session_id"] = session
	return f.call(f.h.handlePublishReviewFindings, payload)
}

func oneFinding(extra map[string]any) []map[string]any {
	finding := map[string]any{"file": "a.go", "line": 3, "severity": "minor", "category": "style", "title": "Slow loop", "body": "It loops twice."}
	for key, value := range extra {
		finding[key] = value
	}
	return []map[string]any{finding}
}

func TestPassNeedsTheReviewersOwnRun(t *testing.T) {
	f := newEvidenceFixture(t)
	requireWSSuccess(t, f.enroll(0, browserCriterion()))
	evidence := map[string]any{"summary": "opened", "command": "pnpm playwright test panel", "outcome": "pass", "level": "browser"}
	revision := map[string]any{"expected_revision": 1}
	f.ran(ruleSession, "call-1", "pnpm playwright test panel", "complete", 0)
	requireWSSuccess(t, f.verify(ruleSession, "A6", revision, evidence))
	pass := map[string]any{"verdict": "pass", "summary": "Looks right"}
	require.Contains(t, errorText(t, f.publish(ruleReviewer, pass)), "independent_verification_missing: criterion=A6")

	// Repeating the implementer's evidence is not a run of one's own.
	requireWSSuccess(t, f.verify(ruleReviewer, "A6", revision, evidence))
	require.Contains(t, errorText(t, f.publish(ruleReviewer, pass)), "independent_verification_missing: criterion=A6")
	f.ran(ruleReviewer, "call-2", "pnpm playwright test panel", "complete", 0)
	requireWSSuccess(t, f.publish(ruleReviewer, pass))
	require.Contains(t, errorText(t, f.publish(ruleReviewer, map[string]any{"verdict": "pass", "findings": oneFinding(map[string]any{"severity": "major"})})), "cannot carry")
}

func TestSecondFailedReviewAsksTheUserOnce(t *testing.T) {
	f := newEvidenceFixture(t)
	questions := f.h.messageCreator.(*bundleRecorder)
	changes := func() *ws.Message {
		return f.publish(ruleReviewer, map[string]any{"verdict": "changes_requested", "findings": oneFinding(nil)})
	}
	first := changes()
	requireWSSuccess(t, first)
	require.NotContains(t, string(first.Payload), "review_round_limit")
	second := changes()
	requireWSSuccess(t, second)
	require.Contains(t, string(second.Payload), "review_round_limit")
	require.Equal(t, 1, questions.calls)

	require.Contains(t, errorText(t, changes()), "review_round_limit")
	move := f.call(f.h.handleMoveTask, map[string]any{"workflow_id": "wf-rules", "workflow_step_id": "step-1",
		"sender_task_id": ruleTask, "sender_session_id": ruleSession})
	require.Contains(t, errorText(t, move), "review_round_limit")
	require.Equal(t, 1, questions.calls)

	// The answer opens the next two rounds.
	_, err := f.db.Exec(`UPDATE task_session_messages SET metadata = json_set(metadata, '$.status', 'answered', '$.response', json('{"selected_options":["continue"]}')) WHERE type = 'clarification_request'`)
	require.NoError(t, err)
	requireWSSuccess(t, changes())
	require.Equal(t, 1, questions.calls)
	requireWSSuccess(t, changes())
	require.Equal(t, 2, questions.calls)
}

type fakeIssueOpener struct {
	opened []string
	labels []string
	err    error
}

func (o *fakeIssueOpener) OpenAgentIssue(_ context.Context, workspaceID, owner, repo, title, _ string, labels []string) (string, error) {
	o.opened, o.labels = append(o.opened, workspaceID+" "+owner+"/"+repo+" "+title), labels
	return "https://github.com/acme/api/issues/1", o.err
}

func TestAgentFiledIssueIsRecordedBeforeItIsOpened(t *testing.T) {
	f := newEvidenceFixture(t)
	ctx := context.Background()
	require.NoError(t, f.repo.CreateRepository(ctx, &models.Repository{ID: "repo-api", WorkspaceID: "ws-rules", Name: "api",
		SourceType: "provider", Provider: "github", ProviderOwner: "acme", ProviderName: "api"}))
	require.NoError(t, f.repo.CreateTaskRepository(ctx, &models.TaskRepository{ID: "tr", TaskID: ruleTask, RepositoryID: "repo-api"}))
	publish := func(extra map[string]any) string {
		response := f.publish(ruleReviewer, map[string]any{"findings": oneFinding(extra)})
		requireWSSuccess(t, response)
		var result struct {
			IDs []string `json:"finding_ids"`
		}
		require.NoError(t, json.Unmarshal(response.Payload, &result))
		return result.IDs[0]
	}
	file := func(id string) *ws.Message {
		return f.call(f.h.handleFileReviewFindingIssue, map[string]any{"finding_id": id, "reason": "Not in this plan", "session_id": ruleReviewer})
	}
	outside := publish(map[string]any{"plan_scope": "out_of_plan"})
	require.Contains(t, errorText(t, file(outside)), "agent_issues_disabled")
	opener := &fakeIssueOpener{err: errors.New("offline")}
	f.h.SetAgentIssueOpener(opener)
	require.Contains(t, errorText(t, file(publish(map[string]any{"title": "Other"}))), "finding_in_plan")
	require.Contains(t, errorText(t, file(publish(map[string]any{"title": "Leaks", "category": "data-loss", "plan_scope": "out_of_plan"}))), "finding_needs_user")
	require.Empty(t, opener.opened)

	require.Contains(t, errorText(t, file(outside)), "GitHub did not open the issue")
	opener.err = nil
	for range 2 {
		filed := file(outside)
		requireWSSuccess(t, filed)
		require.Contains(t, string(filed.Payload), `"thread_post":"Filed an out-of-plan finding as an issue: https://github.com/acme/api/issues/1"`)
	}
	require.Len(t, opener.opened, 2, "one failure, one success, no duplicate")
	require.Equal(t, "ws-rules acme/api Slow loop", opener.opened[1])
	require.Equal(t, []string{"agent-filed"}, opener.labels)
	var states []string
	require.NoError(t, f.db.Select(&states, `SELECT state FROM agent_filed_issues ORDER BY created_at`))
	require.Equal(t, "failed opened", strings.Join(states, " "))

	// No record, no issue.
	later := publish(map[string]any{"title": "Later", "plan_scope": "out_of_plan"})
	_, err := f.db.Exec(`DROP TABLE agent_filed_issues`)
	require.NoError(t, err)
	require.Contains(t, errorText(t, file(later)), "no issue was opened")
	require.Len(t, opener.opened, 2)
}
