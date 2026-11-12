package backendapp

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"

	settingsmodels "github.com/kandev/kandev/internal/agent/settings/models"
	"github.com/kandev/kandev/internal/agent/settings/store"
	"github.com/kandev/kandev/internal/db"
	"github.com/kandev/kandev/internal/office/models"
	officesqlite "github.com/kandev/kandev/internal/office/repository/sqlite"
	taskmodels "github.com/kandev/kandev/internal/task/models"
	tasksqlite "github.com/kandev/kandev/internal/task/repository/sqlite"
	workflowmodels "github.com/kandev/kandev/internal/workflow/models"
	workflowrepo "github.com/kandev/kandev/internal/workflow/repository"
)

type activeTaskTurnReaderFunc func(context.Context, string) (*taskmodels.Turn, error)

func (f activeTaskTurnReaderFunc) GetActiveTurnBySessionID(ctx context.Context, sessionID string) (*taskmodels.Turn, error) {
	return f(ctx, sessionID)
}

func TestActiveTaskTurnOrNilTreatsMissingTurnAsIdle(t *testing.T) {
	ctx := context.Background()
	turn, err := activeTaskTurnOrNil(ctx, activeTaskTurnReaderFunc(func(context.Context, string) (*taskmodels.Turn, error) {
		return nil, sql.ErrNoRows
	}), "session-id")
	if err != nil || turn != nil {
		t.Fatalf("activeTaskTurnOrNil() = (%v, %v), want (nil, nil)", turn, err)
	}

	wantErr := errors.New("turn lookup failed")
	turn, err = activeTaskTurnOrNil(ctx, activeTaskTurnReaderFunc(func(context.Context, string) (*taskmodels.Turn, error) {
		return nil, wantErr
	}), "session-id")
	if turn != nil || !errors.Is(err, wantErr) {
		t.Fatalf("activeTaskTurnOrNil() error = (%v, %v), want (nil, %v)", turn, err, wantErr)
	}
}

func TestHeartbeatTaskListerResolvesStepPrimaryForPlainTask(t *testing.T) {
	ctx := context.Background()
	dbConn, err := db.OpenSQLite(filepath.Join(t.TempDir(), "heartbeat-lister.db"))
	if err != nil {
		t.Fatal(err)
	}
	database := sqlx.NewDb(dbConn, "sqlite3")
	t.Cleanup(func() { _ = database.Close() })
	taskRepo, err := tasksqlite.NewWithDB(database, database, nil)
	if err != nil {
		t.Fatal(err)
	}
	wfRepo, err := workflowrepo.NewWithDB(database, database, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.ExecContext(ctx,
		`INSERT INTO workflows (id, workspace_id, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		"workflow", "workspace", "proof", time.Now().UTC(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := taskRepo.CreateTask(ctx, &taskmodels.Task{
		ID: "plain-heartbeat-task", WorkspaceID: "workspace", WorkflowID: "workflow",
		WorkflowStepID: "drive", Title: "Plain task",
	}); err != nil {
		t.Fatal(err)
	}
	if err := wfRepo.CreateStep(ctx, &workflowmodels.WorkflowStep{
		ID: "drive", WorkflowID: "workflow", Name: "Drive", Position: 0, AgentProfileID: "plain-profile",
	}); err != nil {
		t.Fatal(err)
	}
	lister := &heartbeatTaskLister{tasks: taskRepo, wf: wfRepo}
	got, err := lister.ListActiveTasksAtStep(ctx, "drive")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].TaskID != "plain-heartbeat-task" || got[0].AssigneeAgentProfileID != "plain-profile" {
		t.Fatalf("heartbeat tasks = %+v, want plain task bound to workflow step profile", got)
	}
}

// newTestOfficeRepoForCron builds a real office SQLite repository (plus the
// shared agent_profiles schema owned by internal/agent/settings/store) so
// the cooldown gate regression test exercises the actual SELECT/UPDATE
// statements rather than a fake — this is a repository-column bug
// (reading the wrong table's last_run_finished_at), and a fake would
// hide exactly that class of defect.
func newTestOfficeRepoForCron(t *testing.T) (*officesqlite.Repository, *sqlx.DB) {
	t.Helper()
	dbConn, err := db.OpenSQLite(filepath.Join(t.TempDir(), "cron-cooldown.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	database := sqlx.NewDb(dbConn, "sqlite3")
	t.Cleanup(func() { _ = database.Close() })
	_, cleanup, err := store.Provide(database, database, nil)
	if err != nil {
		t.Fatalf("agent settings store migrations: %v", err)
	}
	t.Cleanup(func() { _ = cleanup() })
	repo, err := officesqlite.NewWithDB(database, database, nil)
	if err != nil {
		t.Fatalf("office migrations: %v", err)
	}
	// agent_profiles.agent_id is a FK into agents (CLI tool registrations);
	// seed one so CreateAgentInstance's insert satisfies it.
	now := time.Now().UTC()
	if _, err := database.ExecContext(context.Background(),
		`INSERT INTO agents (id, name, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		"agent-cli-tool", "cli-tool", now, now,
	); err != nil {
		t.Fatalf("seed agents row: %v", err)
	}
	return repo, database
}

// TestHeartbeatAgentRuntime_AllowFire_ReadsOfficeRuntimeCooldown is the
// regression test for the cooldown-gate defect: AllowFire must gate on
// office_agent_runtime.last_run_finished_at (the column
// Service.stampRunFinished actually maintains), not
// agent_profiles.last_run_finished_at (a same-named column inherited
// from the shared kanban agent-settings table that no Office write path
// ever stamps). Before the fix, AllowFire read the agent_profiles
// column, which stays NULL for Office agents, so the cooldown branch
// never triggered and every case below returned true regardless of the
// office_agent_runtime state.
func TestHeartbeatAgentRuntime_AllowFire_ReadsOfficeRuntimeCooldown(t *testing.T) {
	repo, _ := newTestOfficeRepoForCron(t)
	ctx := context.Background()
	gate := &heartbeatAgentRuntime{office: repo}

	agent := &models.AgentInstance{
		ID:          "agent-cooldown-1",
		WorkspaceID: "ws-1",
		Name:        "cooldown-worker",
		Role:        models.AgentRoleWorker,
		Status:      models.AgentStatusIdle,
		CooldownSec: 60,
	}
	if err := repo.CreateAgentInstance(ctx, agent); err != nil {
		t.Fatalf("create agent: %v", err)
	}

	now := time.Now().UTC()

	// Poison agent_profiles.last_run_finished_at with a value inside the
	// 60s cooldown window (now - 5s), not outside it. If AllowFire were
	// still reading this column instead of office_agent_runtime, this
	// poisoned value alone would gate Case 1 below (no office_agent_runtime
	// row yet, wants true) since it never changes across cases — proving
	// the column is not consulted. Also confirms this column round-trips
	// harmlessly and is not itself relied on by the fixed gate.
	staleAgentProfilesValue := now.Add(-5 * time.Second)
	agent.LastRunFinishedAt = &staleAgentProfilesValue
	if err := repo.UpdateAgentInstance(ctx, agent); err != nil {
		t.Fatalf("poison agent_profiles.last_run_finished_at: %v", err)
	}

	// Case 1: no office_agent_runtime row yet -> an agent that has never
	// run is not gated by cooldown.
	allowed, err := gate.AllowFire(ctx, agent.ID, now)
	if err != nil {
		t.Fatalf("AllowFire (no runtime row): %v", err)
	}
	if !allowed {
		t.Error("AllowFire (no runtime row) = false, want true (never-run agent must not be gated)")
	}

	// Stamp office_agent_runtime.last_run_finished_at to "just now".
	if err := repo.UpdateRuntimeLastRunFinished(ctx, agent.ID, now); err != nil {
		t.Fatalf("stamp runtime: %v", err)
	}
	runtime, err := repo.GetAgentRuntime(ctx, agent.ID)
	if err != nil || runtime == nil || runtime.LastRunFinishedAt == nil {
		t.Fatalf("read stamped runtime: runtime=%+v, err=%v", runtime, err)
	}

	// Case 2: 30s into a 60s cooldown -> blocked.
	allowed, err = gate.AllowFire(ctx, agent.ID, runtime.LastRunFinishedAt.Add(30*time.Second))
	if err != nil {
		t.Fatalf("AllowFire (within cooldown): %v", err)
	}
	if allowed {
		t.Error("AllowFire (within cooldown) = true, want false")
	}

	// Case 3: exactly 60s after the stamp -> cooldown elapsed, allowed.
	allowed, err = gate.AllowFire(ctx, agent.ID, runtime.LastRunFinishedAt.Add(60*time.Second))
	if err != nil {
		t.Fatalf("AllowFire (at cooldown boundary): %v", err)
	}
	if !allowed {
		t.Error("AllowFire (at cooldown boundary) = false, want true")
	}
}

func TestHeartbeatAgentRuntime_AllowFire_NullRuntimeTimestampAllows(t *testing.T) {
	repo, database := newTestOfficeRepoForCron(t)
	ctx := context.Background()
	gate := &heartbeatAgentRuntime{office: repo}
	agent := &models.AgentInstance{
		ID:          "agent-cooldown-null",
		WorkspaceID: "ws-1",
		Name:        "null-timestamp-worker",
		Role:        models.AgentRoleWorker,
		Status:      models.AgentStatusIdle,
		CooldownSec: 60,
	}
	if err := repo.CreateAgentInstance(ctx, agent); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if err := repo.UpdateRuntimeLastRunFinished(ctx, agent.ID, time.Now().UTC()); err != nil {
		t.Fatalf("stamp runtime: %v", err)
	}
	if _, err := database.ExecContext(ctx,
		`UPDATE office_agent_runtime SET last_run_finished_at = NULL WHERE agent_id = ?`,
		agent.ID,
	); err != nil {
		t.Fatalf("clear runtime timestamp: %v", err)
	}

	allowed, err := gate.AllowFire(ctx, agent.ID, time.Now().UTC())
	if err != nil {
		t.Fatalf("AllowFire (null runtime timestamp): %v", err)
	}
	if !allowed {
		t.Error("AllowFire (null runtime timestamp) = false, want true")
	}
}

func TestHeartbeatAgentRuntime_AllowFire_RuntimeLookupErrorBlocks(t *testing.T) {
	repo, database := newTestOfficeRepoForCron(t)
	ctx := context.Background()
	gate := &heartbeatAgentRuntime{office: repo}
	agent := &models.AgentInstance{
		ID:          "agent-cooldown-error",
		WorkspaceID: "ws-1",
		Name:        "lookup-error-worker",
		Role:        models.AgentRoleWorker,
		Status:      models.AgentStatusIdle,
		CooldownSec: 60,
	}
	if err := repo.CreateAgentInstance(ctx, agent); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if _, err := database.ExecContext(ctx, `DROP TABLE office_agent_runtime`); err != nil {
		t.Fatalf("drop runtime table: %v", err)
	}

	allowed, err := gate.AllowFire(ctx, agent.ID, time.Now().UTC())
	if err == nil {
		t.Fatal("AllowFire (runtime lookup error) returned nil error")
	}
	if allowed {
		t.Error("AllowFire (runtime lookup error) = true, want false")
	}
}

// TestHeartbeatAgentRuntime_AllowFire_ZeroCooldownSkipsRuntimeLookup
// pins the existing short-circuit: cooldown_sec <= 0 always allows
// firing without querying office_agent_runtime at all. The runtime
// table is dropped before the call, so an implementation that queries
// it anyway (instead of skipping) would surface as an error here
// rather than an unproven true.
func TestHeartbeatAgentRuntime_AllowFire_ZeroCooldownSkipsRuntimeLookup(t *testing.T) {
	repo, database := newTestOfficeRepoForCron(t)
	ctx := context.Background()
	gate := &heartbeatAgentRuntime{office: repo}

	agent := &models.AgentInstance{
		ID:          "agent-cooldown-2",
		WorkspaceID: "ws-1",
		Name:        "no-cooldown-worker",
		Role:        models.AgentRoleWorker,
		Status:      models.AgentStatusIdle,
		CooldownSec: 0,
	}
	if err := repo.CreateAgentInstance(ctx, agent); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	if _, err := database.ExecContext(ctx, `DROP TABLE office_agent_runtime`); err != nil {
		t.Fatalf("drop office_agent_runtime: %v", err)
	}

	allowed, err := gate.AllowFire(ctx, agent.ID, time.Now().UTC())
	if err != nil {
		t.Fatalf("AllowFire queried office_agent_runtime despite cooldown_sec=0: %v", err)
	}
	if !allowed {
		t.Error("AllowFire (cooldown_sec=0) = false, want true")
	}
}

func TestHeartbeatAgentRuntime_AllowFire_AllowsWorkspaceLessDynamicProfile(t *testing.T) {
	repo, database := newTestOfficeRepoForCron(t)
	settings, cleanup, err := store.Provide(database, database, nil)
	if err != nil {
		t.Fatalf("agent settings store: %v", err)
	}
	t.Cleanup(func() { _ = cleanup() })
	ctx := context.Background()
	if err := settings.CreateAgent(ctx, &settingsmodels.Agent{ID: "dynamic", Name: "dynamic"}); err != nil {
		t.Fatalf("create dynamic agent: %v", err)
	}
	profile := &settingsmodels.AgentProfile{ID: "plain-dynamic", AgentID: "dynamic", Name: "Auto Drive"}
	if err := settings.CreateAgentProfile(ctx, profile); err != nil {
		t.Fatalf("create workspace-less profile: %v", err)
	}
	allowed, err := (&heartbeatAgentRuntime{office: repo, profiles: settings}).AllowFire(ctx, profile.ID, time.Now().UTC())
	if err != nil || !allowed {
		t.Fatalf("AllowFire() = (%v, %v), want (true, nil)", allowed, err)
	}
}
