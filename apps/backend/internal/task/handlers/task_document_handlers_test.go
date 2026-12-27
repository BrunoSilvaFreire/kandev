// Covers the task document WebSocket catalog, detail and reference contracts.
// @doc-scout 2026-12-21 agent=codex/gpt-6 session=kandev:3e81623c-618f-45ac-a50a-78dc84e484d2 task=3dee7fa6-ee2d-4138-b268-7ceb88d0622f
package handlers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kandev/kandev/internal/auth/authn"
	"github.com/kandev/kandev/internal/task/dto"
	"github.com/kandev/kandev/internal/task/models"
	sqliterepo "github.com/kandev/kandev/internal/task/repository/sqlite"
	"github.com/kandev/kandev/internal/task/service"
	ws "github.com/kandev/kandev/pkg/websocket"
)

func newDocumentTestHandlers(t *testing.T) *TaskHandlers {
	t.Helper()
	h, _ := newDocumentTestHandlersWithRepo(t)
	return h
}

func newDocumentTestHandlersWithRepo(t *testing.T) (*TaskHandlers, *sqliterepo.Repository) {
	t.Helper()
	h, repo := newPlanTestHandlersWithRepo(t)
	h.service = service.NewService(service.Repos{
		Tasks: repo, Workspaces: repo, Sessions: repo, TaskRepos: repo,
	}, nil, h.logger, service.RepositoryDiscoveryConfig{})
	h.documentService = service.NewDocumentService(repo, h.logger)
	h.documentCatalog = service.NewDocumentCatalogService(h.documentService, h.planService, h.logger)
	return h, repo
}

func setDocumentFixtureOwner(t *testing.T, repo *sqliterepo.Repository, ownerID string) {
	t.Helper()
	if _, err := repo.DB().ExecContext(context.Background(),
		"UPDATE workspaces SET owner_id = ? WHERE id = ?", ownerID, planTestWS); err != nil {
		t.Fatalf("update workspace owner: %v", err)
	}
}

func TestTaskDocumentsCatalog_A5_SearchScope(t *testing.T) {
	h, repo := newDocumentTestHandlersWithRepo(t)
	ctx := context.Background()
	setDocumentFixtureOwner(t, repo, "fixture-owner")
	ownerCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "fixture-owner", Role: authn.RoleAdmin})
	nonMemberCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "fixture-nonmember", Role: authn.RoleMember})

	sourceSession := "2e51a09c-7a26-4494-8d07-19cc45bbb8cf"
	if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: sourceSession, TaskID: planTaskID}); err != nil {
		t.Fatalf("create source session: %v", err)
	}
	provenance := service.DocumentWriteProvenance{SourceTaskID: planTaskID, SourceSessionID: sourceSession}
	for _, author := range []string{"Draft One", "Draft Two", "Claude Sonnet"} {
		if _, err := h.documentService.CreateOrUpdateDocumentWithProvenance(
			ctx, planTaskID, "technical-design", "custom", "Technical design",
			"Defines the transaction boundary and recovery.", "agent", author, provenance,
		); err != nil {
			t.Fatalf("create document revision %s: %v", author, err)
		}
	}

	out, err := h.wsListTaskDocumentsCatalog(ownerCtx, planMsg(t, ws.ActionTaskDocumentsCatalog,
		`{"task_id":"`+planTaskID+`","query":"  transaction boundary  "}`))
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if out.Type != ws.MessageTypeResponse {
		t.Fatalf("type = %q, want response (payload %s)", out.Type, out.Payload)
	}
	if strings.Contains(string(out.Payload), "Defines the transaction") {
		t.Fatalf("catalog response leaked saved body: %s", out.Payload)
	}
	var body struct {
		Groups           []dto.TaskDocumentCatalogGroupDTO `json:"groups"`
		ContentMatchKeys *[]string                         `json:"content_match_keys"`
	}
	if err := json.Unmarshal(out.Payload, &body); err != nil {
		t.Fatalf("unmarshal catalog: %v", err)
	}
	if body.ContentMatchKeys == nil || len(*body.ContentMatchKeys) != 1 || (*body.ContentMatchKeys)[0] != "technical-design" {
		t.Fatalf("content_match_keys = %v, want [technical-design]", body.ContentMatchKeys)
	}
	var entries []dto.TaskDocumentSummaryDTO
	for _, group := range body.Groups {
		if group.SessionID == nil || *group.SessionID != sourceSession {
			t.Fatalf("group session = %v, want %s", group.SessionID, sourceSession)
		}
		entries = append(entries, group.Entries...)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %+v, want one authorized match", entries)
	}
	entry := entries[0]
	if entry.Key != "technical-design" || entry.Title != "Technical design" || entry.Type != "custom" {
		t.Fatalf("entry identity = %+v", entry)
	}
	if entry.LatestRevisionNumber != 3 {
		t.Fatalf("latest_revision_number = %d, want 3", entry.LatestRevisionNumber)
	}
	if entry.CreatedAt.IsZero() || entry.UpdatedAt.IsZero() {
		t.Fatalf("entry timestamps = %v/%v, want head timestamps", entry.CreatedAt, entry.UpdatedAt)
	}
	if entry.AuthorKind != "agent" || entry.AuthorName != "Claude Sonnet" {
		t.Fatalf("entry author = %q/%q, want agent/Claude Sonnet", entry.AuthorKind, entry.AuthorName)
	}
	if entry.SourceTaskID == nil || *entry.SourceTaskID != planTaskID {
		t.Fatalf("source_task_id = %v, want %s", entry.SourceTaskID, planTaskID)
	}
	if entry.SourceSessionID == nil || *entry.SourceSessionID != sourceSession {
		t.Fatalf("source_session_id = %v, want %s", entry.SourceSessionID, sourceSession)
	}

	// An empty query omits content_match_keys and returns the same metadata.
	emptyOut, err := h.wsListTaskDocumentsCatalog(ownerCtx, planMsg(t, ws.ActionTaskDocumentsCatalog,
		`{"task_id":"`+planTaskID+`"}`))
	if err != nil || emptyOut.Type != ws.MessageTypeResponse {
		t.Fatalf("empty query catalog = %+v, err %v", emptyOut, err)
	}
	var emptyBody map[string]json.RawMessage
	if err := json.Unmarshal(emptyOut.Payload, &emptyBody); err != nil {
		t.Fatal(err)
	}
	if _, present := emptyBody["content_match_keys"]; present {
		t.Fatalf("empty query response = %s, want content_match_keys omitted", emptyOut.Payload)
	}

	// A non-member and a missing task both get the same NOT_FOUND response.
	for name, tc := range map[string]struct {
		ctx     context.Context
		payload string
	}{
		"non-member":   {nonMemberCtx, `{"task_id":"` + planTaskID + `","query":"transaction boundary"}`},
		"missing-task": {ownerCtx, `{"task_id":"missing-task","query":"transaction boundary"}`},
	} {
		t.Run(name, func(t *testing.T) {
			resp, err := h.wsListTaskDocumentsCatalog(tc.ctx, planMsg(t, ws.ActionTaskDocumentsCatalog, tc.payload))
			if err != nil {
				t.Fatalf("handler error: %v", err)
			}
			var payload ws.ErrorPayload
			if resp.Type != ws.MessageTypeError || json.Unmarshal(resp.Payload, &payload) != nil {
				t.Fatalf("response = %s, want error payload", resp.Payload)
			}
			if payload.Code != ws.ErrorCodeNotFound || payload.Message != "Task documents unavailable" {
				t.Fatalf("error = %+v, want NOT_FOUND Task documents unavailable", payload)
			}
		})
	}

	// Missing task_id and overlong queries are validation errors before any read.
	missingID, err := h.wsListTaskDocumentsCatalog(ownerCtx, planMsg(t, ws.ActionTaskDocumentsCatalog, `{"query":"transaction boundary"}`))
	if err != nil {
		t.Fatalf("missing task id: %v", err)
	}
	var validation ws.ErrorPayload
	if missingID.Type != ws.MessageTypeError || json.Unmarshal(missingID.Payload, &validation) != nil ||
		validation.Code != ws.ErrorCodeValidation || validation.Message != "task_id is required" {
		t.Fatalf("missing task_id response = %s", missingID.Payload)
	}
	tooLong := strings.Repeat("a", 257)
	overlong, err := h.wsListTaskDocumentsCatalog(ownerCtx, planMsg(t, ws.ActionTaskDocumentsCatalog,
		`{"task_id":"`+planTaskID+`","query":"`+tooLong+`"}`))
	if err != nil {
		t.Fatalf("overlong query: %v", err)
	}
	validation = ws.ErrorPayload{}
	if overlong.Type != ws.MessageTypeError || json.Unmarshal(overlong.Payload, &validation) != nil ||
		validation.Code != ws.ErrorCodeValidation || validation.Message != "query must be at most 256 characters" {
		t.Fatalf("overlong query response = %s", overlong.Payload)
	}
}

func TestTaskDocumentsCatalog_DeniedSourceRemovesLinkDestination(t *testing.T) {
	h, repo := newDocumentTestHandlersWithRepo(t)
	ctx := context.Background()
	setDocumentFixtureOwner(t, repo, "fixture-owner")
	ownerCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "fixture-owner", Role: authn.RoleAdmin})
	if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: "missing-session", TaskID: planTaskID}); err != nil {
		t.Fatalf("create source session: %v", err)
	}
	if _, err := h.documentService.CreateOrUpdateDocumentWithProvenance(
		ctx, planTaskID, "technical-design", "custom", "Technical design", "body", "agent", "Claude Sonnet",
		service.DocumentWriteProvenance{SourceTaskID: planTaskID, SourceSessionID: "missing-session"},
	); err != nil {
		t.Fatalf("create document: %v", err)
	}
	// The source session row exists but belongs to another task: the recorded
	// source pair no longer resolves, so the link destination is removed while
	// the readable metadata and legacy source session remain.
	if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: "other-task-session", TaskID: planlessID}); err != nil {
		t.Fatalf("create other task session: %v", err)
	}
	if _, err := h.documentService.CreateOrUpdateDocumentWithProvenance(
		ctx, planTaskID, "other-design", "custom", "Other design", "body", "agent", "Agent",
		service.DocumentWriteProvenance{SourceTaskID: planTaskID, SourceSessionID: "other-task-session"},
	); err != nil {
		t.Fatalf("create mismatched document: %v", err)
	}

	out, err := h.wsListTaskDocumentsCatalog(ownerCtx, planMsg(t, ws.ActionTaskDocumentsCatalog,
		`{"task_id":"`+planTaskID+`"}`))
	if err != nil || out.Type != ws.MessageTypeResponse {
		t.Fatalf("catalog = %+v, err %v", out, err)
	}
	var body struct {
		Groups []dto.TaskDocumentCatalogGroupDTO `json:"groups"`
	}
	if err := json.Unmarshal(out.Payload, &body); err != nil {
		t.Fatal(err)
	}
	for _, group := range body.Groups {
		for _, entry := range group.Entries {
			if entry.Key == "other-design" {
				if entry.SourceTaskID != nil {
					t.Fatalf("mismatched source_task_id = %v, want omitted", *entry.SourceTaskID)
				}
				if entry.SourceSessionID == nil || *entry.SourceSessionID != "other-task-session" {
					t.Fatalf("legacy source_session_id = %v, want preserved", entry.SourceSessionID)
				}
				if entry.AuthorName != "Agent" {
					t.Fatalf("author_name = %q, want readable fallback", entry.AuthorName)
				}
			}
		}
	}
}

func TestTaskDocumentsCatalog_LegacyRowAgainstSchema(t *testing.T) {
	h, repo := newDocumentTestHandlersWithRepo(t)
	ctx := context.Background()
	if err := repo.CreateDocument(ctx, &models.TaskDocument{
		TaskID: planTaskID, Key: "legacy-notes", Type: "notes", Title: "Legacy notes",
		Content: "legacy body", AuthorKind: "user", AuthorName: "User",
	}); err != nil {
		t.Fatalf("create legacy document: %v", err)
	}
	out, err := h.wsListTaskDocumentsCatalog(ctx, planMsg(t, ws.ActionTaskDocumentsCatalog,
		`{"task_id":"`+planTaskID+`"}`))
	if err != nil || out.Type != ws.MessageTypeResponse {
		t.Fatalf("catalog = %+v, err %v", out, err)
	}
	var body struct {
		Groups []dto.TaskDocumentCatalogGroupDTO `json:"groups"`
	}
	if err := json.Unmarshal(out.Payload, &body); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, group := range body.Groups {
		for _, entry := range group.Entries {
			if entry.Key != "legacy-notes" {
				continue
			}
			found = true
			if entry.LatestRevisionNumber != 0 || entry.AuthorName != "User" || entry.AuthorKind != "user" {
				t.Fatalf("legacy entry = %+v, want unversioned head author", entry)
			}
		}
	}
	if !found {
		t.Fatal("legacy row missing from catalog")
	}
}

func TestTaskDocumentsCatalog_MergesPlanAndDocuments(t *testing.T) {
	h := newDocumentTestHandlers(t)
	ctx := context.Background()

	if _, err := h.planService.CreatePlan(ctx, service.CreatePlanRequest{
		TaskID: planTaskID, Title: "Plan", Content: "# Plan", CreatedBy: "user",
	}); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if _, err := h.documentService.CreateOrUpdateDocument(ctx, planTaskID, "architecture", "custom", "Architecture", "# Arch", "agent", "Agent"); err != nil {
		t.Fatalf("create document: %v", err)
	}

	out, err := h.wsListTaskDocumentsCatalog(ctx, planMsg(t, ws.ActionTaskDocumentsCatalog, `{"task_id":"`+planTaskID+`"}`))
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if out.Type != ws.MessageTypeResponse {
		t.Fatalf("type = %q, want response (payload %s)", out.Type, out.Payload)
	}
	var body struct {
		Groups []dto.TaskDocumentCatalogGroupDTO `json:"groups"`
	}
	if err := json.Unmarshal(out.Payload, &body); err != nil {
		t.Fatalf("unmarshal catalog: %v", err)
	}
	var keys []string
	for _, group := range body.Groups {
		for _, entry := range group.Entries {
			keys = append(keys, entry.Key)
		}
	}
	if len(keys) != 2 || keys[0] != "plan" || keys[1] != "architecture" {
		t.Fatalf("catalog keys = %v, want [plan architecture]", keys)
	}
}

func TestTaskDocumentReferenceResolvesOnlyRecordedSessionRevision(t *testing.T) {
	service.SetTenancyEnforced(true)
	t.Cleanup(func() { service.SetTenancyEnforced(false) })
	h, repo := newPlanTestHandlersWithRepo(t)
	h.service = service.NewService(service.Repos{Tasks: repo, Workspaces: repo}, nil, h.logger, service.RepositoryDiscoveryConfig{})
	h.documentService = service.NewDocumentService(repo, h.logger)
	h.documentCatalog = service.NewDocumentCatalogService(h.documentService, h.planService, h.logger)
	ctx := context.Background()
	if err := repo.CreateTaskSession(ctx, &models.TaskSession{ID: "source-session", TaskID: planTaskID}); err != nil {
		t.Fatal(err)
	}
	doc, err := h.documentService.CreateOrUpdateDocumentWithProvenance(
		ctx, planTaskID, "architecture", "spec", "Architecture", "body", "agent", "Agent",
		service.DocumentWriteProvenance{SourceTaskID: planTaskID, SourceSessionID: "source-session"},
	)
	if err != nil {
		t.Fatal(err)
	}
	msg := func(sessionID string) *ws.Message {
		return planMsg(t, ws.ActionTaskDocumentReference, `{"task_id":"`+planTaskID+`","session_id":"`+sessionID+`","document_id":"`+doc.ID+`"}`)
	}
	out, err := h.wsResolveTaskDocumentReference(ctx, msg("source-session"))
	if err != nil || out.Type != ws.MessageTypeResponse {
		t.Fatalf("resolve response = %+v, err %v", out, err)
	}
	var result struct {
		Key   string `json:"key"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(out.Payload, &result); err != nil {
		t.Fatal(err)
	}
	if result.Key != "architecture" || result.Title != "Architecture" {
		t.Fatalf("reference metadata = %+v", result)
	}
	missing, err := h.wsResolveTaskDocumentReference(ctx, msg("other-session"))
	if err != nil || missing.Type != ws.MessageTypeError {
		t.Fatalf("mismatched source session response = %+v, err %v; want unavailable error", missing, err)
	}
	var unavailable ws.ErrorPayload
	if err := json.Unmarshal(missing.Payload, &unavailable); err != nil {
		t.Fatal(err)
	}

	setDocumentFixtureOwner(t, repo, "workspace-owner")
	deniedCtx := authn.WithIdentity(ctx, authn.Identity{UserID: "unauthorized-caller", Role: authn.RoleMember})
	denied, err := h.wsResolveTaskDocumentReference(deniedCtx, msg("source-session"))
	if err != nil || denied.Type != ws.MessageTypeError {
		t.Fatalf("unauthorized reference response = %+v, err %v; want unavailable error", denied, err)
	}
	var deniedError ws.ErrorPayload
	if err := json.Unmarshal(denied.Payload, &deniedError); err != nil {
		t.Fatal(err)
	}
	if deniedError.Code != unavailable.Code || deniedError.Message != unavailable.Message {
		t.Fatalf("denied error = %+v, missing-reference error = %+v", deniedError, unavailable)
	}
}

func TestTaskDocumentGet_PlanKey(t *testing.T) {
	h := newDocumentTestHandlers(t)
	ctx := context.Background()

	if _, err := h.planService.CreatePlan(ctx, service.CreatePlanRequest{
		TaskID: planTaskID, Title: "Plan", Content: "# Plan body", CreatedBy: "user",
	}); err != nil {
		t.Fatalf("create plan: %v", err)
	}

	out, err := h.wsGetTaskDocument(ctx, planMsg(t, ws.ActionTaskDocumentGet, `{"task_id":"`+planTaskID+`","key":"plan"}`))
	if err != nil {
		t.Fatalf("get plan document: %v", err)
	}
	var detail dto.TaskDocumentDetailDTO
	if err := json.Unmarshal(out.Payload, &detail); err != nil {
		t.Fatalf("unmarshal detail: %v", err)
	}
	if !detail.IsPlan || detail.Key != "plan" {
		t.Fatalf("detail = %+v, want plan entry", detail)
	}
	if detail.Content != "# Plan body" {
		t.Fatalf("content = %q, want plan body", detail.Content)
	}
}

func TestTaskDocumentGet_UnknownKey(t *testing.T) {
	h := newDocumentTestHandlers(t)
	out, err := h.wsGetTaskDocument(context.Background(),
		planMsg(t, ws.ActionTaskDocumentGet, `{"task_id":"`+planTaskID+`","key":"missing"}`))
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if out.Type != ws.MessageTypeError {
		t.Fatalf("type = %q, want error", out.Type)
	}
}

func TestTaskDocumentRevisions_PlanKey(t *testing.T) {
	h := newDocumentTestHandlers(t)
	ctx := context.Background()

	if _, err := h.planService.CreatePlan(ctx, service.CreatePlanRequest{
		TaskID: planTaskID, Title: "Plan", Content: "# Plan", CreatedBy: "user",
	}); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	if _, err := h.planService.UpdatePlan(ctx, service.UpdatePlanRequest{
		TaskID: planTaskID, Title: "Plan", Content: "# Plan v2", CreatedBy: "user",
	}); err != nil {
		t.Fatalf("update plan: %v", err)
	}

	out, err := h.wsListTaskDocumentRevisions(ctx, planMsg(t, ws.ActionTaskDocumentRevisionsList, `{"task_id":"`+planTaskID+`","key":"plan","limit":1}`))
	if err != nil {
		t.Fatalf("list revisions: %v", err)
	}
	var body struct {
		Revisions []dto.TaskDocumentRevisionDTO `json:"revisions"`
	}
	if err := json.Unmarshal(out.Payload, &body); err != nil {
		t.Fatalf("unmarshal revisions: %v", err)
	}
	if len(body.Revisions) != 1 {
		t.Fatalf("revisions = %d, want 1 (limit)", len(body.Revisions))
	}
	if body.Revisions[0].Content != "" {
		t.Fatalf("revision list leaked content")
	}
}

func TestTaskDocumentRevisions_CursorPagination(t *testing.T) {
	h := newDocumentTestHandlers(t)
	ctx := context.Background()

	for _, author := range []string{"A", "B", "C"} {
		if _, err := h.documentService.CreateOrUpdateDocument(ctx, planTaskID, "arch", "custom", "Arch", "v", "agent", author); err != nil {
			t.Fatalf("create revision %s: %v", author, err)
		}
	}

	first := listDocumentRevisionNumbers(t, h, ctx, `{"task_id":"`+planTaskID+`","key":"arch","limit":2}`)
	if len(first) != 2 || first[0] != 3 || first[1] != 2 {
		t.Fatalf("first page = %v, want [3 2]", first)
	}

	second := listDocumentRevisionNumbers(t, h, ctx, `{"task_id":"`+planTaskID+`","key":"arch","limit":2,"before_revision":2}`)
	if len(second) != 1 || second[0] != 1 {
		t.Fatalf("second page = %v, want [1]", second)
	}
}

func TestTaskDocumentRevisions_DefaultLimitIsBounded(t *testing.T) {
	h := newDocumentTestHandlers(t)
	ctx := context.Background()

	if service.NormalizeDocumentRevisionPageSize(0) != service.DefaultDocumentRevisionPageSize {
		t.Fatalf("zero limit must normalize to the server default")
	}
	if service.NormalizeDocumentRevisionPageSize(1_000_000) != service.MaxDocumentRevisionPageSize {
		t.Fatalf("oversized limit must clamp to the server maximum")
	}

	if _, err := h.planService.CreatePlan(ctx, service.CreatePlanRequest{
		TaskID: planTaskID, Title: "Plan", Content: "# Plan", CreatedBy: "user",
	}); err != nil {
		t.Fatalf("create plan: %v", err)
	}
	out, err := h.wsListTaskDocumentRevisions(ctx, planMsg(t, ws.ActionTaskDocumentRevisionsList,
		`{"task_id":"`+planTaskID+`","key":"plan"}`))
	if err != nil {
		t.Fatalf("list revisions: %v", err)
	}
	var body struct {
		Revisions []dto.TaskDocumentRevisionDTO `json:"revisions"`
	}
	if err := json.Unmarshal(out.Payload, &body); err != nil {
		t.Fatalf("unmarshal revisions: %v", err)
	}
	if len(body.Revisions) != 1 {
		t.Fatalf("plan revisions = %d, want 1", len(body.Revisions))
	}
}

func listDocumentRevisionNumbers(t *testing.T, h *TaskHandlers, ctx context.Context, payload string) []int {
	t.Helper()
	out, err := h.wsListTaskDocumentRevisions(ctx, planMsg(t, ws.ActionTaskDocumentRevisionsList, payload))
	if err != nil {
		t.Fatalf("list revisions: %v", err)
	}
	if out.Type != ws.MessageTypeResponse {
		t.Fatalf("type = %q, want response (payload %s)", out.Type, out.Payload)
	}
	var body struct {
		Revisions []dto.TaskDocumentRevisionDTO `json:"revisions"`
	}
	if err := json.Unmarshal(out.Payload, &body); err != nil {
		t.Fatalf("unmarshal revisions: %v", err)
	}
	numbers := make([]int, 0, len(body.Revisions))
	for _, rev := range body.Revisions {
		numbers = append(numbers, rev.RevisionNumber)
	}
	return numbers
}
