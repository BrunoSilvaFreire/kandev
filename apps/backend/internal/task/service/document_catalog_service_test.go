package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/task/models"
)

type fakeCatalogRepo struct {
	docs      []*models.TaskDocument
	revisions map[string][]*models.TaskDocumentRevision
	calls     int
}

func (f *fakeCatalogRepo) ListDocuments(_ context.Context, _ string) ([]*models.TaskDocument, error) {
	return f.docs, nil
}

func (f *fakeCatalogRepo) GetLatestDocumentRevision(_ context.Context, _ string, key string) (*models.TaskDocumentRevision, error) {
	f.calls++
	revs := f.revisions[key]
	if len(revs) == 0 {
		return nil, nil
	}
	return revs[0], nil
}

type fakePlanCatalogReader struct {
	plan      *models.TaskPlan
	revisions []*models.TaskPlanRevision
	latest    *models.TaskPlanRevision
	calls     int
}

func (f *fakePlanCatalogReader) GetPlan(_ context.Context, _ string) (*models.TaskPlan, error) {
	return f.plan, nil
}

func (f *fakePlanCatalogReader) GetLatestRevision(_ context.Context, _ string) (*models.TaskPlanRevision, error) {
	f.calls++
	if f.latest != nil {
		return f.latest, nil
	}
	if len(f.revisions) == 0 {
		return nil, nil
	}
	return f.revisions[0], nil
}

func TestDocumentCatalog_MergesPlanFirstAndMetadataOnly(t *testing.T) {
	now := time.Now().UTC()
	sess := "sess-alpha"
	step := "step-impl"
	repo := &fakeCatalogRepo{
		docs: []*models.TaskDocument{
			{ID: "d1", TaskID: "t1", Key: "architecture", Type: "custom", Title: "Architecture", Content: "secret body", AuthorKind: "agent", AuthorName: "Head Author", CreatedAt: now.Add(-time.Hour), UpdatedAt: now},
			{ID: "d2", TaskID: "t1", Key: "plan", Type: "plan", Title: "Shadowed plan", Content: "shadow", UpdatedAt: now},
		},
		revisions: map[string][]*models.TaskDocumentRevision{
			"architecture": {
				{ID: "r1", TaskID: "t1", DocumentKey: "architecture", RevisionNumber: 3, AuthorKind: "agent", AuthorName: "Claude Sonnet", SourceSessionID: &sess, SourceWorkflowStepID: &step, CreatedAt: now, UpdatedAt: now},
				{ID: "r0", TaskID: "t1", DocumentKey: "architecture", RevisionNumber: 2, CreatedAt: now, UpdatedAt: now},
			},
		},
	}
	plans := &fakePlanCatalogReader{
		plan:      &models.TaskPlan{ID: "p1", TaskID: "t1", Title: "Plan", Content: "# Plan", CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now},
		revisions: []*models.TaskPlanRevision{{ID: "pr2", TaskID: "t1", RevisionNumber: 2, WorkflowStepID: "step-plan", AuthorKind: "agent", AuthorName: "Architect", AuthorSessionID: "plan-session"}},
	}
	svc := NewDocumentCatalogService(repo, plans, nil)

	entries, err := svc.Catalog(context.Background(), "t1")
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2 (shadowed plan excluded)", len(entries))
	}
	if !entries[0].IsPlan || entries[0].Key != "plan" {
		t.Fatalf("first entry = %+v, want synthetic plan first", entries[0])
	}
	if entries[0].LatestRevisionNumber != 2 {
		t.Fatalf("plan revision number = %d, want 2", entries[0].LatestRevisionNumber)
	}
	if entries[0].SourceWorkflowStepID == nil || *entries[0].SourceWorkflowStepID != "step-plan" {
		t.Fatalf("plan source step = %v, want step-plan", entries[0].SourceWorkflowStepID)
	}
	if entries[0].AuthorName != "Architect" || entries[0].AuthorKind != "agent" {
		t.Fatalf("plan author = %q/%q, want Architect/agent", entries[0].AuthorKind, entries[0].AuthorName)
	}
	if entries[0].SourceSessionID == nil || *entries[0].SourceSessionID != "plan-session" {
		t.Fatalf("plan source session = %v, want plan-session", entries[0].SourceSessionID)
	}
	if entries[0].CreatedAt != plans.plan.CreatedAt {
		t.Fatalf("plan created_at = %v, want head timestamp", entries[0].CreatedAt)
	}
	arch := entries[1]
	if arch.Key != "architecture" || arch.LatestRevisionNumber != 3 {
		t.Fatalf("architecture entry = %+v", arch)
	}
	if arch.SourceSessionID == nil || *arch.SourceSessionID != "sess-alpha" {
		t.Fatalf("architecture source session = %v, want sess-alpha", arch.SourceSessionID)
	}
	if arch.AuthorName != "Claude Sonnet" {
		t.Fatalf("architecture author = %q, want latest revision author", arch.AuthorName)
	}
	if arch.CreatedAt != now.Add(-time.Hour) {
		t.Fatalf("architecture created_at = %v, want head created_at", arch.CreatedAt)
	}
}

func TestDocumentCatalog_GroupedByProducingSession(t *testing.T) {
	now := time.Now().UTC()
	alpha := "sess-alpha"
	repo := &fakeCatalogRepo{
		docs: []*models.TaskDocument{
			{ID: "d1", TaskID: "t1", Key: "alpha-doc", Type: "custom", Title: "Alpha", UpdatedAt: now},
			{ID: "d2", TaskID: "t1", Key: "legacy-doc", Type: "custom", Title: "Legacy", UpdatedAt: now},
		},
		revisions: map[string][]*models.TaskDocumentRevision{
			"alpha-doc":  {{ID: "r1", RevisionNumber: 1, SourceSessionID: &alpha}},
			"legacy-doc": {{ID: "r2", RevisionNumber: 1}},
		},
	}
	plans := &fakePlanCatalogReader{}
	svc := NewDocumentCatalogService(repo, plans, nil)

	groups, err := svc.CatalogGrouped(context.Background(), "t1")
	if err != nil {
		t.Fatalf("catalog grouped: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	if groups[0].SessionID == nil || *groups[0].SessionID != "sess-alpha" {
		t.Fatalf("first group session = %v, want sess-alpha", groups[0].SessionID)
	}
	if groups[1].SessionID != nil {
		t.Fatalf("legacy group session = %v, want nil", groups[1].SessionID)
	}
}

func TestDocumentCatalog_RequiresTaskID(t *testing.T) {
	svc := NewDocumentCatalogService(&fakeCatalogRepo{}, &fakePlanCatalogReader{}, nil)
	if _, err := svc.Catalog(context.Background(), ""); err != ErrDocumentTaskRequired {
		t.Fatalf("err = %v, want ErrDocumentTaskRequired", err)
	}
}

func TestDocumentCatalog_SearchMatchesCurrentHeadBodiesWithoutExtraCalls(t *testing.T) {
	now := time.Now().UTC()
	session := "sess-search"
	repo := &fakeCatalogRepo{
		docs: []*models.TaskDocument{
			{ID: "d1", TaskID: "t1", Key: "technical-design", Type: "custom", Title: "Technical design", Content: "Defines the Transaction Boundary and recovery.", UpdatedAt: now},
			{ID: "d2", TaskID: "t1", Key: "binary", Type: "attachment", Title: "Diagram", Content: "transaction boundary", UpdatedAt: now},
			{ID: "d3", TaskID: "t1", Key: "plan", Type: "plan", Title: "Shadowed", Content: "transaction boundary", UpdatedAt: now},
		},
		revisions: map[string][]*models.TaskDocumentRevision{
			"technical-design": {{ID: "r1", RevisionNumber: 3, AuthorKind: "agent", AuthorName: "Claude Sonnet", SourceSessionID: &session}},
			"binary":           {{ID: "r2", RevisionNumber: 1}},
		},
	}
	plans := &fakePlanCatalogReader{plan: &models.TaskPlan{ID: "p1", TaskID: "t1", Title: "Plan", Content: "No matching body", UpdatedAt: now}}
	svc := NewDocumentCatalogService(repo, plans, nil)

	beforeRepo, beforePlans := repo.calls, plans.calls
	result, err := svc.CatalogWithOptions(context.Background(), "t1", DocumentCatalogOptions{Query: "transaction boundary"})
	if err != nil {
		t.Fatalf("catalog search: %v", err)
	}
	if repo.calls != beforeRepo+2 || plans.calls != beforePlans+1 {
		t.Fatalf("search calls repo=%d plans=%d, want one latest lookup per entry", repo.calls-beforeRepo, plans.calls-beforePlans)
	}
	if len(result.ContentMatchKeys) != 1 || result.ContentMatchKeys[0] != "technical-design" {
		t.Fatalf("content match keys = %v, want [technical-design]", result.ContentMatchKeys)
	}
	var keys []string
	for _, group := range result.Groups {
		for _, entry := range group.Entries {
			keys = append(keys, entry.Key)
		}
	}
	if len(keys) != 3 || keys[0] != "plan" || keys[1] != "binary" || keys[2] != "technical-design" {
		t.Fatalf("catalog keys = %v, want [plan binary technical-design]", keys)
	}

	empty, err := svc.CatalogWithOptions(context.Background(), "t1", DocumentCatalogOptions{})
	if err != nil {
		t.Fatalf("catalog empty query: %v", err)
	}
	if empty.ContentMatchKeys != nil {
		t.Fatalf("empty query content keys = %v, want nil (omitted)", empty.ContentMatchKeys)
	}

	noHits, err := svc.CatalogWithOptions(context.Background(), "t1", DocumentCatalogOptions{Query: "missing phrase"})
	if err != nil {
		t.Fatalf("catalog no hits: %v", err)
	}
	if noHits.ContentMatchKeys == nil || len(noHits.ContentMatchKeys) != 0 {
		t.Fatalf("no-hit content keys = %#v, want non-nil empty slice", noHits.ContentMatchKeys)
	}
}

func TestDocumentCatalog_LegacyRowFallsBackToHeadAuthor(t *testing.T) {
	now := time.Now().UTC()
	repo := &fakeCatalogRepo{
		docs: []*models.TaskDocument{
			{ID: "d1", TaskID: "t1", Key: "legacy", Type: "notes", Title: "Legacy notes", Content: "body", AuthorKind: "user", AuthorName: "User", CreatedAt: now.Add(-time.Hour), UpdatedAt: now},
		},
		revisions: map[string][]*models.TaskDocumentRevision{},
	}
	svc := NewDocumentCatalogService(repo, &fakePlanCatalogReader{}, nil)
	entries, err := svc.Catalog(context.Background(), "t1")
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	entry := entries[0]
	if entry.LatestRevisionNumber != 0 {
		t.Fatalf("legacy latest revision = %d, want 0 (unversioned)", entry.LatestRevisionNumber)
	}
	if entry.AuthorKind != "user" || entry.AuthorName != "User" {
		t.Fatalf("legacy author = %q/%q, want head fallback", entry.AuthorKind, entry.AuthorName)
	}
	if entry.SourceTaskID != nil || entry.SourceSessionID != nil {
		t.Fatalf("legacy source = %v/%v, want nil", entry.SourceTaskID, entry.SourceSessionID)
	}
}

func TestDocumentCatalog_LatestRevisionReadFailurePropagates(t *testing.T) {
	repo := &failingLatestCatalogRepo{err: errors.New("boom")}
	svc := NewDocumentCatalogService(repo, &fakePlanCatalogReader{}, nil)
	if _, err := svc.Catalog(context.Background(), "t1"); err == nil {
		t.Fatal("catalog error = nil, want latest revision failure")
	}
}

type failingLatestCatalogRepo struct{ err error }

func (f *failingLatestCatalogRepo) ListDocuments(context.Context, string) ([]*models.TaskDocument, error) {
	return []*models.TaskDocument{{ID: "d1", TaskID: "t1", Key: "k"}}, nil
}
func (f *failingLatestCatalogRepo) GetLatestDocumentRevision(context.Context, string, string) (*models.TaskDocumentRevision, error) {
	return nil, f.err
}
