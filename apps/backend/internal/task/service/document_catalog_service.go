package service

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/task/models"
)

// PlanDocumentKey is the reserved document key for the synthetic, authoritative
// Plan entry in the task document catalog. A general document with this key is
// always shadowed by the plan stored in task_plans.
const PlanDocumentKey = "plan"

// documentCatalogRepo is the metadata surface the catalog needs. It never loads
// document bodies beyond the task-scoped head list, and uses a one-row latest
// revision window per document.
type documentCatalogRepo interface {
	ListDocuments(ctx context.Context, taskID string) ([]*models.TaskDocument, error)
	GetLatestDocumentRevision(ctx context.Context, taskID, key string) (*models.TaskDocumentRevision, error)
}

// planCatalogReader is the read surface for the synthetic Plan entry.
type planCatalogReader interface {
	GetPlan(ctx context.Context, taskID string) (*models.TaskPlan, error)
	GetLatestRevision(ctx context.Context, taskID string) (*models.TaskPlanRevision, error)
}

// DocumentCatalogEntry is one metadata-only catalog row. Content is never part
// of a catalog response; callers load it only after a selection.
type DocumentCatalogEntry struct {
	Key                  string    `json:"key"`
	Title                string    `json:"title"`
	Type                 string    `json:"type"`
	IsPlan               bool      `json:"is_plan"`
	LatestRevisionNumber int       `json:"latest_revision_number"`
	CreatedAt            time.Time `json:"created_at"`
	UpdatedAt            time.Time `json:"updated_at"`
	AuthorKind           string    `json:"author_kind,omitempty"`
	AuthorName           string    `json:"author_name,omitempty"`
	// SourceSessionID, SourceTaskID and SourceWorkflowStepID are the latest
	// revision's producing provenance. Nil means Unknown/legacy: the fields are
	// never inferred from timestamps or the task's current step.
	SourceTaskID         *string `json:"source_task_id,omitempty"`
	SourceSessionID      *string `json:"source_session_id,omitempty"`
	SourceWorkflowStepID *string `json:"source_workflow_step_id,omitempty"`
	// SupersededBy is the key of the handoff that replaced this one.
	SupersededBy string `json:"superseded_by,omitempty"`
}

// DocumentCatalogGroup collects entries whose latest revision came from the
// same producing session. A nil SessionID is the Unknown/legacy group.
type DocumentCatalogGroup struct {
	SessionID *string                `json:"session_id,omitempty"`
	Entries   []DocumentCatalogEntry `json:"entries"`
}

// DocumentCatalogOptions narrows the catalog read. Query is trimmed and
// validated by the transport boundary; an empty query skips content matching.
type DocumentCatalogOptions struct {
	Query string
}

// DocumentCatalogResult is the grouped catalog plus the keys whose saved head
// body contains the nonempty query. ContentMatchKeys is nil for an empty query
// and a non-nil (possibly empty) slice for a content search.
type DocumentCatalogResult struct {
	Groups           []DocumentCatalogGroup
	ContentMatchKeys []string
}

// DocumentCatalogService merges the authoritative Plan with general task
// documents into one metadata-only catalog.
type DocumentCatalogService struct {
	docs  documentCatalogRepo
	plans planCatalogReader
	log   *logger.Logger
}

// NewDocumentCatalogService creates a DocumentCatalogService.
func NewDocumentCatalogService(docs documentCatalogRepo, plans planCatalogReader, log *logger.Logger) *DocumentCatalogService {
	return &DocumentCatalogService{docs: docs, plans: plans, log: log}
}

type catalogCandidate struct {
	entry   DocumentCatalogEntry
	content string
	isText  bool
}

// Catalog returns the merged, metadata-only catalog. The synthetic Plan entry
// wins any document_key collision. Entries are ordered plan-first then by key.
func (s *DocumentCatalogService) Catalog(ctx context.Context, taskID string) ([]DocumentCatalogEntry, error) {
	candidates, _, err := s.collect(ctx, taskID, "")
	if err != nil {
		return nil, err
	}
	entries := make([]DocumentCatalogEntry, 0, len(candidates))
	for _, candidate := range candidates {
		entries = append(entries, candidate.entry)
	}
	return entries, nil
}

// CatalogGrouped returns the catalog grouped by latest-revision producing
// session, preserving the catalog's stable order within each group. Groups are
// ordered by first appearance, so the plan-first ordering survives.
func (s *DocumentCatalogService) CatalogGrouped(ctx context.Context, taskID string) ([]DocumentCatalogGroup, error) {
	result, err := s.CatalogWithOptions(ctx, taskID, DocumentCatalogOptions{})
	if err != nil {
		return nil, err
	}
	return result.Groups, nil
}

// CatalogWithOptions returns the grouped catalog and, for a nonempty query,
// the keys whose current saved head body contains the literal query.
func (s *DocumentCatalogService) CatalogWithOptions(
	ctx context.Context, taskID string, opts DocumentCatalogOptions,
) (DocumentCatalogResult, error) {
	candidates, matchKeys, err := s.collect(ctx, taskID, opts.Query)
	if err != nil {
		return DocumentCatalogResult{}, err
	}
	entries := make([]DocumentCatalogEntry, 0, len(candidates))
	for _, candidate := range candidates {
		entries = append(entries, candidate.entry)
	}
	return DocumentCatalogResult{
		Groups:           groupCatalogEntries(entries),
		ContentMatchKeys: matchKeys,
	}, nil
}

func groupCatalogEntries(entries []DocumentCatalogEntry) []DocumentCatalogGroup {
	groups := make([]DocumentCatalogGroup, 0)
	index := make(map[string]int)
	for _, entry := range entries {
		key := legacySessionGroupKey
		if entry.SourceSessionID != nil {
			key = *entry.SourceSessionID
		}
		position, ok := index[key]
		if !ok {
			groups = append(groups, DocumentCatalogGroup{SessionID: entry.SourceSessionID})
			position = len(groups) - 1
			index[key] = position
		}
		groups[position].Entries = append(groups[position].Entries, entry)
	}
	return groups
}

const legacySessionGroupKey = "\x00legacy"

func (s *DocumentCatalogService) collect(
	ctx context.Context, taskID, query string,
) ([]catalogCandidate, []string, error) {
	if taskID == "" {
		return nil, nil, ErrDocumentTaskRequired
	}
	candidates := make([]catalogCandidate, 0)
	planEntry, planContent, err := s.planEntry(ctx, taskID)
	if err != nil {
		return nil, nil, err
	}
	if planEntry != nil {
		candidates = append(candidates, catalogCandidate{
			entry: *planEntry, content: planContent, isText: true,
		})
	}

	docs, err := s.docs.ListDocuments(ctx, taskID)
	if err != nil {
		return nil, nil, fmt.Errorf("list documents for catalog: %w", err)
	}
	if docs, err = appendContractDocument(ctx, s.docs, taskID, docs); err != nil {
		return nil, nil, fmt.Errorf("add contract to catalog: %w", err)
	}
	for _, doc := range docs {
		if doc == nil || doc.Key == PlanDocumentKey {
			// The synthetic Plan entry is authoritative for this key.
			continue
		}
		entry, err := s.documentEntry(ctx, doc)
		if err != nil {
			return nil, nil, err
		}
		candidates = append(candidates, catalogCandidate{
			entry:   entry,
			content: doc.Content,
			isText:  strings.ToLower(strings.TrimSpace(doc.Type)) != docTypeAttachment,
		})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].entry.IsPlan != candidates[j].entry.IsPlan {
			return candidates[i].entry.IsPlan
		}
		return candidates[i].entry.Key < candidates[j].entry.Key
	})
	if query == "" {
		return candidates, nil, nil
	}
	needle := strings.ToLower(query)
	keys := make([]string, 0)
	for _, candidate := range candidates {
		if !candidate.isText {
			continue
		}
		if strings.Contains(strings.ToLower(candidate.content), needle) {
			keys = append(keys, candidate.entry.Key)
		}
	}
	return candidates, keys, nil
}

func (s *DocumentCatalogService) planEntry(
	ctx context.Context, taskID string,
) (*DocumentCatalogEntry, string, error) {
	plan, err := s.plans.GetPlan(ctx, taskID)
	if err != nil {
		return nil, "", fmt.Errorf("get plan for catalog: %w", err)
	}
	if plan == nil {
		return nil, "", nil
	}
	entry := &DocumentCatalogEntry{
		Key:       PlanDocumentKey,
		Title:     plan.Title,
		Type:      "plan",
		IsPlan:    true,
		CreatedAt: plan.CreatedAt,
		UpdatedAt: plan.UpdatedAt,
	}
	latest, err := s.plans.GetLatestRevision(ctx, taskID)
	if err != nil {
		return nil, "", fmt.Errorf("get latest plan revision for catalog: %w", err)
	}
	if latest != nil {
		entry.LatestRevisionNumber = latest.RevisionNumber
		entry.AuthorKind = latest.AuthorKind
		entry.AuthorName = latest.AuthorName
		if latest.WorkflowStepID != "" {
			stepID := latest.WorkflowStepID
			entry.SourceWorkflowStepID = &stepID
		}
		if latest.AuthorSessionID != "" {
			sessionID := latest.AuthorSessionID
			entry.SourceSessionID = &sessionID
		}
	}
	return entry, plan.Content, nil
}

func (s *DocumentCatalogService) documentEntry(
	ctx context.Context, doc *models.TaskDocument,
) (DocumentCatalogEntry, error) {
	entry := DocumentCatalogEntry{
		Key:        doc.Key,
		Title:      doc.Title,
		Type:       doc.Type,
		CreatedAt:  doc.CreatedAt,
		UpdatedAt:  doc.UpdatedAt,
		AuthorKind: doc.AuthorKind,
		AuthorName: doc.AuthorName,

		SupersededBy: doc.SupersededBy,
	}
	latest, err := s.docs.GetLatestDocumentRevision(ctx, doc.TaskID, doc.Key)
	if err != nil {
		return entry, fmt.Errorf("latest revision for document %q: %w", doc.Key, err)
	}
	if latest != nil {
		entry.LatestRevisionNumber = latest.RevisionNumber
		entry.AuthorKind = latest.AuthorKind
		entry.AuthorName = latest.AuthorName
		entry.SourceTaskID = latest.SourceTaskID
		entry.SourceSessionID = latest.SourceSessionID
		entry.SourceWorkflowStepID = latest.SourceWorkflowStepID
	}
	return entry, nil
}
