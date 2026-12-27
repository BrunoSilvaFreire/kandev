package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/db"
	"github.com/kandev/kandev/internal/events/bus"
	backendmcp "github.com/kandev/kandev/internal/mcp/handlers"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository/sqlite"
	"github.com/kandev/kandev/internal/task/service"
	v1 "github.com/kandev/kandev/pkg/api/v1"
	ws "github.com/kandev/kandev/pkg/websocket"
	mcpsdk "github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

// The acceptance examples in the approved plan name one fixture: a task in a
// workspace, a bound session, an approved plan revision, and a gate already at
// revision 1 with criterion I1. Reusing those identifiers keeps every test
// traceable to its A-ID.
const (
	gateFixtureTaskID           = "0137609e-7848-46ac-b25c-b9d0d7c11f61"
	gateFixtureWorkspaceID      = "cd70bb1d-9f85-4b71-8d44-79235a6ce8b7"
	gateFixtureSessionID        = "4b9d6304-8abd-4fd6-b8bd-3a013f80fdb6"
	gateFixtureWorkflowID       = "workflow-completion-gate-reenrollment"
	gateFixturePlanRevisionID   = "e4aad5bd-cd25-4dda-ac93-b1b9aeb2a19d"
	gateFixturePlanWriteVersion = "1b31bce9-4f80-4ed2-b882-d1b8ed74c59a"
	gateFixtureCriterionID      = "I1"
	gateFixtureCriterionText    = "Verify billing display"
	gateFixtureWorkspaceOwner   = "user-gate-owner"

	// The gate starts bound to a superseded approved plan so a successful
	// replacement is observable as clearing the stale-plan blocker: the plan
	// head has moved to gateFixturePlanRevisionID by the time the tool is
	// called, exactly like the reported task.
	gateFixtureSupersededRevisionID   = "plan-revision-superseded"
	gateFixtureSupersededWriteVersion = "plan-write-version-superseded"
)

// completionGateJourneyOptions controls the caller identity and its workspace
// reach. A nil identity dispatches unscoped, which is what an auth-disabled
// single-user instance does.
type completionGateJourneyOptions struct {
	identity   *authn.Identity
	memberRole string
}

// completionGateJourney wires the real task service, repository, backend
// handlers, and task-mode MCP server, so each acceptance example exercises the
// whole adapter to repository path rather than a mocked backend.
type completionGateJourney struct {
	server  *Server
	service *service.Service
	repo    *sqlite.Repository
	backend *completionGateRecordingBackend
}

// completionGateRecordingBackend captures the adapter payload and attaches the
// caller identity, which is the same context the in-session MCP scoping
// resolver produces for a bound agent session.
type completionGateRecordingBackend struct {
	client      BackendClient
	identity    *authn.Identity
	lastAction  string
	lastPayload map[string]interface{}
}

func (b *completionGateRecordingBackend) RequestPayload(ctx context.Context, action string, payload, result interface{}) error {
	b.lastAction = action
	if mapped, ok := payload.(map[string]interface{}); ok {
		b.lastPayload = mapped
	}
	if b.identity != nil {
		ctx = authn.WithIdentity(ctx, *b.identity)
	}
	return b.client.RequestPayload(ctx, action, payload, result)
}

func newCompletionGateJourney(t *testing.T, opts completionGateJourneyOptions) *completionGateJourney {
	t.Helper()
	log := newTestLogger(t)

	conn, err := db.OpenSQLite(filepath.Join(t.TempDir(), "completion-gate.db"))
	require.NoError(t, err)
	database := sqlx.NewDb(conn, "sqlite3")
	t.Cleanup(func() { require.NoError(t, database.Close()) })
	repo, err := sqlite.NewWithDB(database, database, log)
	require.NoError(t, err)
	eventBus := bus.NewMemoryEventBus(log)
	t.Cleanup(eventBus.Close)
	taskSvc := service.NewService(service.Repos{
		Workspaces:       repo,
		Tasks:            repo,
		TaskRepos:        repo,
		WorkspaceFolders: repo,
		Workflows:        repo,
		Messages:         repo,
		Turns:            repo,
		Sessions:         repo,
		GitSnapshots:     repo,
		RepoEntities:     repo,
		Executors:        repo,
		Environments:     repo,
		TaskEnvironments: repo,
		Reviews:          repo,
	}, eventBus, log, service.RepositoryDiscoveryConfig{})

	ctx := context.Background()
	now := time.Now().UTC()
	require.NoError(t, repo.CreateWorkspace(ctx, &models.Workspace{
		ID: gateFixtureWorkspaceID, Name: "Completion gate", OwnerID: gateFixtureWorkspaceOwner,
	}))
	require.NoError(t, repo.CreateWorkflow(ctx, &models.Workflow{
		ID: gateFixtureWorkflowID, WorkspaceID: gateFixtureWorkspaceID, Name: "Kanban",
	}))
	require.NoError(t, repo.CreateTask(ctx, &models.Task{
		ID: gateFixtureTaskID, WorkspaceID: gateFixtureWorkspaceID, WorkflowID: gateFixtureWorkflowID,
		Title: "Completion gate fixture", State: v1.TaskStateInProgress, Priority: "medium",
		CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, repo.CreateTaskSession(ctx, &models.TaskSession{
		ID: gateFixtureSessionID, TaskID: gateFixtureTaskID,
		State: models.TaskSessionStateWaitingForInput, IsPrimary: true,
	}))
	seedGateSupersededPlan(t, ctx, repo)
	gate, err := repo.SetTaskCompletionCriteria(ctx, models.TaskCompletionCriteriaChange{
		TaskID: gateFixtureTaskID, WorkspaceID: gateFixtureWorkspaceID, ExpectedRevision: 0,
		PlanRevisionID: gateFixtureSupersededRevisionID, ActorKind: "agent", ActorID: "architect-session",
		Criteria: []models.TaskCompletionCriterion{{
			ID:          gateFixtureCriterionID,
			Description: gateFixtureCriterionText,
			EvidenceSubject: models.TaskCompletionEvidenceSubject{
				Kind: models.TaskCompletionEvidencePlanIncrement, ID: gateFixtureCriterionID,
			},
		}},
	})
	require.NoError(t, err)
	require.EqualValues(t, 1, gate.Revision)
	seedGateApprovedPlan(t, ctx, repo)
	gate, err = repo.GetTaskCompletionGate(ctx, gateFixtureTaskID)
	require.NoError(t, err)
	require.EqualValues(t, 1, gate.Revision)
	require.True(t, gate.PlanStale, "fixture must start with the stale-plan blocker the repair clears")

	if opts.memberRole != "" {
		require.NotNil(t, opts.identity)
		require.NoError(t, repo.UpsertWorkspaceMember(ctx, &models.WorkspaceMember{
			WorkspaceID: gateFixtureWorkspaceID, UserID: opts.identity.UserID, Role: opts.memberRole,
		}))
	}

	dispatcher := ws.NewDispatcher()
	backendmcp.NewHandlers(taskSvc, nil, nil, nil, nil, repo, repo, eventBus, nil, nil, nil, nil, log).
		RegisterHandlers(dispatcher)
	backend := &completionGateRecordingBackend{
		client: NewDispatcherBackendClient(dispatcher, log), identity: opts.identity,
	}
	server := New(backend, gateFixtureSessionID, gateFixtureTaskID, 10005, log, "", false, ModeTask)
	return &completionGateJourney{server: server, service: taskSvc, repo: repo, backend: backend}
}

// seedGateSupersededPlan writes the plan state the gate is enrolled against
// before the plan is revised: a head, its revision snapshot, and an approval
// receipt that agree with each other.
func seedGateSupersededPlan(t *testing.T, ctx context.Context, repo *sqlite.Repository) {
	t.Helper()
	now := time.Now().UTC()
	_, err := repo.DB().ExecContext(ctx, `
		INSERT INTO task_plans (id, task_id, title, content, created_by, created_at, updated_at, write_version)
		VALUES (?, ?, 'Plan', 'Plan content', 'agent', ?, ?, ?)
	`, "plan-"+gateFixtureTaskID, gateFixtureTaskID, now, now, gateFixtureSupersededWriteVersion)
	require.NoError(t, err)
	_, err = repo.DB().ExecContext(ctx, `
		INSERT INTO task_plan_revisions (id, task_id, revision_number, title, content, author_kind, author_name, workflow_step_id, created_at, updated_at, write_version)
		VALUES (?, ?, 1, 'Plan', 'Plan content', 'agent', 'architect', 'step-plan', ?, ?, ?)
	`, gateFixtureSupersededRevisionID, gateFixtureTaskID, now, now, gateFixtureSupersededWriteVersion)
	require.NoError(t, err)
	_, err = repo.DB().ExecContext(ctx, `
		INSERT INTO task_plan_approval_receipts (id, task_id, plan_revision_id, write_version, decision, subject_edited, created_at)
		VALUES (?, ?, ?, ?, 'approve', 0, ?)
	`, "receipt-"+gateFixtureSupersededRevisionID, gateFixtureTaskID, gateFixtureSupersededRevisionID, gateFixtureSupersededWriteVersion, now)
	require.NoError(t, err)
}

// seedGateApprovedPlan moves the plan head to the revised, approved revision the
// typed tools must bind against. A repo-level test helper cannot be imported
// from this package, so the fixture seeds the same rows directly.
func seedGateApprovedPlan(t *testing.T, ctx context.Context, repo *sqlite.Repository) {
	t.Helper()
	now := time.Now().UTC()
	_, err := repo.DB().ExecContext(ctx, `
		INSERT INTO task_plans (id, task_id, title, content, created_by, created_at, updated_at, write_version)
		VALUES (?, ?, 'Plan', 'Plan content', 'agent', ?, ?, ?)
		ON CONFLICT(task_id) DO UPDATE SET write_version = excluded.write_version
	`, "plan-"+gateFixtureTaskID, gateFixtureTaskID, now, now, gateFixturePlanWriteVersion)
	require.NoError(t, err)
	_, err = repo.DB().ExecContext(ctx, `
		INSERT INTO task_plan_revisions (id, task_id, revision_number, title, content, author_kind, author_name, workflow_step_id, created_at, updated_at, write_version)
		VALUES (?, ?, 2, 'Plan', 'Plan content', 'agent', 'architect', 'step-plan', ?, ?, ?)
	`, gateFixturePlanRevisionID, gateFixtureTaskID, now, now, gateFixturePlanWriteVersion)
	require.NoError(t, err)
	_, err = repo.DB().ExecContext(ctx, `
		INSERT INTO task_plan_approval_receipts (id, task_id, plan_revision_id, write_version, decision, subject_edited, created_at)
		VALUES (?, ?, ?, ?, 'approve', 0, ?)
	`, "receipt-"+gateFixturePlanRevisionID, gateFixtureTaskID, gateFixturePlanRevisionID, gateFixturePlanWriteVersion, now)
	require.NoError(t, err)
}

// completionGateSetArgs builds A1's request. A nil intent omits the flag, an
// explicit pointer forwards exactly that boolean.
func completionGateSetArgs(intent *bool) map[string]interface{} {
	args := map[string]interface{}{
		"task_id":           gateFixtureTaskID,
		"expected_revision": 1,
		"plan_revision_id":  gateFixturePlanRevisionID,
		"criteria": []map[string]interface{}{{
			"id":          gateFixtureCriterionID,
			"description": gateFixtureCriterionText,
			"evidence_subject": map[string]interface{}{
				"kind": "plan_increment", "id": gateFixtureCriterionID,
			},
		}},
	}
	if intent != nil {
		args["replacement_intent"] = *intent
	}
	return args
}

// completionGateEnrollArgs builds A3's request with the same omission rule.
func completionGateEnrollArgs(intent *bool) map[string]interface{} {
	args := map[string]interface{}{
		"task_id":           gateFixtureTaskID,
		"expected_revision": 1,
		"plan_revision_id":  gateFixturePlanRevisionID,
		"increments": []map[string]interface{}{{
			"id":          gateFixtureCriterionID,
			"description": gateFixtureCriterionText,
		}},
	}
	if intent != nil {
		args["replacement_intent"] = *intent
	}
	return args
}

func (j *completionGateJourney) requireGateRevision(t *testing.T, want int64) *models.TaskCompletionGateSnapshot {
	t.Helper()
	gate, err := j.service.GetTaskCompletionGate(context.Background(), gateFixtureTaskID)
	require.NoError(t, err)
	require.Equal(t, want, gate.Revision)
	return gate
}

func TestCompletionGateA1SetAcceptsExplicitReplacement(t *testing.T) {
	journey := newCompletionGateJourney(t, completionGateJourneyOptions{})
	intent := true

	result := callTool(t, journey.server, "set_task_completion_criteria_kandev", completionGateSetArgs(&intent))
	require.False(t, result.IsError, firstText(t, result))
	require.Equal(t, ws.ActionMCPSetTaskCompletionCriteria, journey.backend.lastAction)
	require.Equal(t, true, journey.backend.lastPayload["replacement_intent"])
	require.Equal(t, gateFixtureSessionID, journey.backend.lastPayload["sender_session_id"])

	var snapshot map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(firstText(t, result)), &snapshot))
	require.Equal(t, gateFixtureTaskID, snapshot["task_id"])
	require.Equal(t, gateFixtureWorkspaceID, snapshot["workspace_id"])
	require.EqualValues(t, 2, snapshot["revision"])
	require.Equal(t, gateFixturePlanRevisionID, snapshot["plan_revision_id"])
	require.Equal(t, gateFixturePlanWriteVersion, snapshot["plan_write_version"])
	require.Equal(t, gateFixturePlanWriteVersion, snapshot["current_plan_write_version"])
	require.NotContains(t, snapshot, "plan_stale")
	require.Equal(t, true, snapshot["blocked"])
	// TODO: assert snapshot["blockers"] is exactly [{criterion_id: I1, reason: unverified}] (A1 body) so a lingering plan_revision_stale blocker fails here too.

	criteria, ok := snapshot["criteria"].([]interface{})
	require.True(t, ok)
	require.Len(t, criteria, 1)
	criterion, ok := criteria[0].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, gateFixtureCriterionID, criterion["id"])
	require.Equal(t, gateFixtureCriterionText, criterion["description"])
	require.EqualValues(t, 1, criterion["criterion_revision"])
	subject, ok := criterion["evidence_subject"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "plan_increment", subject["kind"])
	require.Equal(t, gateFixtureCriterionID, subject["id"])

	journey.requireGateRevision(t, 2)
}

func TestCompletionGateA2SetRefusesAbsentIntent(t *testing.T) {
	explicitFalse := false
	for name, intent := range map[string]*bool{"omitted": nil, "false": &explicitFalse} {
		t.Run(name, func(t *testing.T) {
			journey := newCompletionGateJourney(t, completionGateJourneyOptions{})

			result := callTool(t, journey.server, "set_task_completion_criteria_kandev", completionGateSetArgs(intent))
			require.True(t, result.IsError)
			if intent == nil {
				require.NotContains(t, journey.backend.lastPayload, "replacement_intent")
			} else {
				require.Equal(t, false, journey.backend.lastPayload["replacement_intent"])
			}
			// The tool renders the backend message behind its error-code prefix;
			// the shared conflict wording is the acceptance body.
			require.Equal(t,
				"backend error [CONFLICT]: task completion criteria conflict: criteria already exist; set replacement_intent=true to replace them; current_revision=1 changed_criteria=none",
				firstText(t, result))

			gate := journey.requireGateRevision(t, 1)
			require.Equal(t, gateFixtureCriterionText, gate.Criteria[0].Description)
			require.EqualValues(t, 1, gate.Criteria[0].CriterionRevision)
		})
	}
}

func TestCompletionGateA3EnrollAcceptsExplicitReplacement(t *testing.T) {
	journey := newCompletionGateJourney(t, completionGateJourneyOptions{})
	intent := true

	result := callTool(t, journey.server, "enroll_task_plan_increments_kandev", completionGateEnrollArgs(&intent))
	require.False(t, result.IsError, firstText(t, result))
	require.Equal(t, ws.ActionMCPEnrollTaskPlanIncrements, journey.backend.lastAction)
	require.Equal(t, true, journey.backend.lastPayload["replacement_intent"])
	require.Equal(t, gateFixtureSessionID, journey.backend.lastPayload["sender_session_id"])

	var snapshot map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(firstText(t, result)), &snapshot))
	require.Equal(t, gateFixtureTaskID, snapshot["task_id"])
	require.Equal(t, gateFixtureWorkspaceID, snapshot["workspace_id"])
	require.EqualValues(t, 2, snapshot["revision"])
	require.Equal(t, gateFixturePlanRevisionID, snapshot["plan_revision_id"])
	require.Equal(t, gateFixturePlanWriteVersion, snapshot["plan_write_version"])
	require.Equal(t, gateFixturePlanWriteVersion, snapshot["current_plan_write_version"])
	require.NotContains(t, snapshot, "plan_stale")
	require.Equal(t, true, snapshot["blocked"])

	criteria, ok := snapshot["criteria"].([]interface{})
	require.True(t, ok)
	require.Len(t, criteria, 1)
	criterion, ok := criteria[0].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, gateFixtureCriterionID, criterion["id"])
	require.Equal(t, gateFixtureCriterionText, criterion["description"])
	require.EqualValues(t, 1, criterion["criterion_revision"])
	// TODO: assert blockers and evidence_subject like A1; A3's body is specified as identical to A1's snapshot.

	journey.requireGateRevision(t, 2)
}

func TestCompletionGateA4EnrollRefusesAbsentIntent(t *testing.T) {
	explicitFalse := false
	for name, intent := range map[string]*bool{"omitted": nil, "false": &explicitFalse} {
		t.Run(name, func(t *testing.T) {
			journey := newCompletionGateJourney(t, completionGateJourneyOptions{})

			result := callTool(t, journey.server, "enroll_task_plan_increments_kandev", completionGateEnrollArgs(intent))
			require.True(t, result.IsError)
			if intent == nil {
				require.NotContains(t, journey.backend.lastPayload, "replacement_intent")
			} else {
				require.Equal(t, false, journey.backend.lastPayload["replacement_intent"])
			}
			require.Equal(t,
				"backend error [CONFLICT]: task completion criteria conflict: criteria already exist; set replacement_intent=true to replace them; current_revision=1 changed_criteria=none",
				firstText(t, result))

			gate := journey.requireGateRevision(t, 1)
			require.Equal(t, gateFixtureCriterionText, gate.Criteria[0].Description)
		})
	}
}

func TestCompletionGateA5RejectsMissingRequiredFields(t *testing.T) {
	journey := newCompletionGateJourney(t, completionGateJourneyOptions{})
	intent := true

	setArgs := completionGateSetArgs(&intent)
	delete(setArgs, "criteria")
	setResult := callTool(t, journey.server, "set_task_completion_criteria_kandev", setArgs)
	require.True(t, setResult.IsError)
	require.Equal(t,
		`invalid arguments for set_task_completion_criteria_kandev: validation failed at $ (keyword: required; missing: "criteria")`,
		firstText(t, setResult))
	require.Empty(t, journey.backend.lastAction, "schema validation must not reach the backend")

	enrollArgs := completionGateEnrollArgs(&intent)
	delete(enrollArgs, "increments")
	enrollResult := callTool(t, journey.server, "enroll_task_plan_increments_kandev", enrollArgs)
	require.True(t, enrollResult.IsError)
	require.Equal(t,
		`invalid arguments for enroll_task_plan_increments_kandev: validation failed at $ (keyword: required; missing: "increments")`,
		firstText(t, enrollResult))
	require.Empty(t, journey.backend.lastAction, "schema validation must not reach the backend")

	gate := journey.requireGateRevision(t, 1)
	require.Equal(t, gateFixtureCriterionText, gate.Criteria[0].Description)
}

// TestCompletionGateA6HidesTaskWithoutReadAccess proves the resource-existence
// boundary still holds. The identity is attached at the backend-dispatch seam,
// which is where both the in-session scoping resolver and the authenticated
// external endpoint place the caller's scope.
func TestCompletionGateA6HidesTaskWithoutReadAccess(t *testing.T) {
	identity := authn.Identity{UserID: "user-without-workspace-reach", Role: authn.RoleMember}
	journey := newCompletionGateJourney(t, completionGateJourneyOptions{identity: &identity})
	intent := true

	result := callTool(t, journey.server, "set_task_completion_criteria_kandev", completionGateSetArgs(&intent))
	require.True(t, result.IsError)
	require.Equal(t,
		"backend error [NOT_FOUND]: task not found",
		firstText(t, result))

	gate := journey.requireGateRevision(t, 1)
	require.Equal(t, gateFixtureCriterionText, gate.Criteria[0].Description)
}

func TestCompletionGateA7RejectsCallerWithoutTaskWrite(t *testing.T) {
	identity := authn.Identity{UserID: "user-workspace-viewer", Role: authn.RoleMember}
	journey := newCompletionGateJourney(t, completionGateJourneyOptions{
		identity: &identity, memberRole: "viewer",
	})
	intent := true

	result := callTool(t, journey.server, "set_task_completion_criteria_kandev", completionGateSetArgs(&intent))
	require.True(t, result.IsError)
	require.Equal(t,
		"backend error [FORBIDDEN]: access denied to task",
		firstText(t, result))

	gate := journey.requireGateRevision(t, 1)
	require.Equal(t, gateFixtureCriterionText, gate.Criteria[0].Description)
}

func TestCompletionGateA8RejectsStalePlanApproval(t *testing.T) {
	journey := newCompletionGateJourney(t, completionGateJourneyOptions{})
	// The plan head moved after the receipt was issued, so the approved revision
	// no longer names current content and the gate must refuse the write.
	_, err := journey.repo.DB().ExecContext(context.Background(),
		`UPDATE task_plans SET write_version = ? WHERE task_id = ?`, "edited-after-approval", gateFixtureTaskID)
	require.NoError(t, err)
	intent := true

	result := callTool(t, journey.server, "enroll_task_plan_increments_kandev", completionGateEnrollArgs(&intent))
	require.True(t, result.IsError)
	require.Equal(t,
		"backend error [task_completion_gate_blocked]: task completion requirements are not satisfied",
		firstText(t, result))

	gate := journey.requireGateRevision(t, 1)
	require.Equal(t, gateFixtureCriterionText, gate.Criteria[0].Description)
	require.Equal(t, gateFixtureSupersededRevisionID, gate.PlanRevisionID)
	require.Equal(t, "edited-after-approval", gate.CurrentPlanWriteVersion)
	require.True(t, gate.PlanStale)
}

func TestCompletionGateEvidenceSchemasAdvertiseStructuredFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  json.RawMessage
	}{
		{name: "verify_task_completion_criterion_kandev", raw: taskCompletionEvidenceToolSchema()},
		{name: "manage_task_completion_criteria_kandev", raw: manageTaskCompletionCriteriaToolSchema()},
	} {
		var schema map[string]interface{}
		require.NoError(t, json.Unmarshal(tc.raw, &schema), tc.name)
		props := schema["properties"].(map[string]interface{})
		evidence := props["evidence"].(map[string]interface{})
		evProps := evidence["properties"].(map[string]interface{})
		for _, field := range []string{"summary", "reference", "command", "artifact", "observed_result", "outcome", "subject"} {
			require.Contains(t, evProps, field, "%s schema missing evidence.%s", tc.name, field)
		}
	}
}

func TestCompletionGateMissingRevisionAuditedAndSurfacedInBoardResource(t *testing.T) {
	journey := newCompletionGateJourney(t, completionGateJourneyOptions{})

	// Calling verify_task_completion_criterion_kandev without expected_revision must
	// still reach the backend handler, which answers with the revision to send. The
	// correction is not a conduct event.
	res := callTool(t, journey.server, "verify_task_completion_criterion_kandev", map[string]interface{}{
		"criterion_id": gateFixtureCriterionID,
		"evidence": map[string]interface{}{
			"summary": "No revision",
			"command": "go test ./...",
			"outcome": "pass",
		},
	})
	require.True(t, res.IsError)
	require.Contains(t, firstText(t, res), "expected_revision is required; current_revision=1")

	// Evidence that was not run is recorded, and the digest projects it.
	res = callTool(t, journey.server, "verify_task_completion_criterion_kandev", map[string]interface{}{
		"criterion_id": gateFixtureCriterionID, "expected_revision": 1,
		"evidence": map[string]interface{}{"summary": "Skipped", "command": "go test ./...", "outcome": "not_run"},
	})
	require.True(t, res.IsError)

	events, err := journey.repo.ListConductEvents(context.Background(), gateFixtureTaskID, 10)
	require.NoError(t, err)
	require.Len(t, events, 1)
	require.Equal(t, models.ConductKindEvidenceNotRun, events[0].Kind)

	// Producer board digest (tasks://board) projects the same conduct event.
	contents, err := journey.server.readBoardResource(context.Background(), "tasks://board")
	require.NoError(t, err)
	require.Len(t, contents, 1)
	var board taskBoardPayload
	require.NoError(t, json.Unmarshal([]byte(contents[0].(mcpsdk.TextResourceContents).Text), &board))
	require.Len(t, board.Tasks, 1)
	require.Len(t, board.Tasks[0].ConductEvents, 1)
	require.Equal(t, models.ConductKindEvidenceNotRun, board.Tasks[0].ConductEvents[0].Kind)
	require.Equal(t, models.ConductClassTelemetry, board.Tasks[0].ConductEvents[0].Class)
}

func TestOpenItemsAndDelegationRefusalSurfacedInTaskHealthAndBoardResource(t *testing.T) {
	journey := newCompletionGateJourney(t, completionGateJourneyOptions{})
	ctx := context.Background()

	require.NoError(t, journey.repo.AppendConductEvent(ctx, &models.ConductEvent{
		TaskID:    gateFixtureTaskID,
		SessionID: gateFixtureSessionID,
		Rule:      models.ConductRuleOpenItems,
		Kind:      models.ConductKindOpenItemsBlock,
		Actor:     gateFixtureSessionID,
		Detail:    "1 open review item(s); first: blocker (blocker)",
	}))
	require.NoError(t, journey.repo.AppendConductEvent(ctx, &models.ConductEvent{
		TaskID:    gateFixtureTaskID,
		SessionID: "sess-sibling",
		Rule:      models.ConductRuleDelegationScope,
		Kind:      models.ConductKindDelegationScopeDenied,
		Actor:     "sess-sibling",
		Detail:    "delegation_missing: no active delegation grant (profile=prof-sibling)",
	}))

	healthRes := callTool(t, journey.server, "get_task_health_kandev", map[string]interface{}{"task_id": gateFixtureTaskID})
	require.False(t, healthRes.IsError)
	var health map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(firstText(t, healthRes)), &health))
	healthEvents, ok := health["conduct_events"].([]interface{})
	require.True(t, ok)
	require.Len(t, healthEvents, 2)

	contents, err := journey.server.readBoardResource(ctx, "tasks://board")
	require.NoError(t, err)
	require.Len(t, contents, 1)
	var board taskBoardPayload
	require.NoError(t, json.Unmarshal([]byte(contents[0].(mcpsdk.TextResourceContents).Text), &board))
	require.Len(t, board.Tasks, 1)
	require.Len(t, board.Tasks[0].ConductEvents, 2)
	kinds := []models.ConductEventKind{
		board.Tasks[0].ConductEvents[0].Kind,
		board.Tasks[0].ConductEvents[1].Kind,
	}
	require.Contains(t, kinds, models.ConductKindOpenItemsBlock)
	require.Contains(t, kinds, models.ConductKindDelegationScopeDenied)
}
