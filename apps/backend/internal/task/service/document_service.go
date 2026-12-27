package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/events/bus"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository"
)

// Document-specific sentinel errors.
var (
	ErrDocumentNotFound     = errors.New("document not found")
	ErrDocumentKeyRequired  = errors.New("document key is required")
	ErrDocumentTaskRequired = errors.New("task_id is required")
	ErrInvalidPathComponent = errors.New("invalid path component")
)

// safePathComponent rejects taskID / key values that could traverse the
// attachments root via "..", embedded separators, or null bytes. The HTTP
// handler accepts these from clients, so the service layer is the right
// place to enforce containment before they hit filepath.Join.
func safePathComponent(s string) error {
	if s == "" || s == "." || s == ".." {
		return ErrInvalidPathComponent
	}
	for _, r := range s {
		if r == '/' || r == '\\' || r == 0 {
			return ErrInvalidPathComponent
		}
	}
	return nil
}

const (
	maxAttachmentBytes       = 10 * 1024 * 1024 // 10 MB
	defaultDocCoalesceWindow = 5 * time.Minute
	docTypeAttachment        = "attachment"
)

// Revision-history paging bounds. A caller that omits a limit gets the default;
// a larger request is clamped so one call cannot load unbounded history.
const (
	DefaultDocumentRevisionPageSize = 50
	MaxDocumentRevisionPageSize     = 200
)

// NormalizeDocumentRevisionPageSize clamps a requested page size into the
// server's supported range, applying the default when none was requested.
func NormalizeDocumentRevisionPageSize(limit int) int {
	if limit <= 0 {
		return DefaultDocumentRevisionPageSize
	}
	if limit > MaxDocumentRevisionPageSize {
		return MaxDocumentRevisionPageSize
	}
	return limit
}

// docRepo is the minimal repository surface DocumentService depends on.
type docRepo interface {
	repository.DocumentRepository
}

// DocumentService provides task document business logic including CRUD,
// revision management, revert, and attachment handling.
type DocumentService struct {
	repo                 docRepo
	logger               *logger.Logger
	eventBus             bus.EventBus
	coalesceWindow       time.Duration
	createAttachmentFile func(string) (documentAttachmentFile, error)
}

// SetEventBus wires post-commit document invalidation publication. It must be
// called before serving writes.
func (s *DocumentService) SetEventBus(eventBus bus.EventBus) {
	s.eventBus = eventBus
}

// publishDocumentChanged emits a task-scoped invalidation hint after a
// committed document mutation. Publication is bounded and best-effort; bus
// failures never change the committed mutation result.
func (s *DocumentService) publishDocumentChanged(ctx context.Context, taskID, key string) {
	if s.eventBus == nil || taskID == "" || key == "" {
		return
	}
	publishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	payload := map[string]interface{}{
		"task_id":      taskID,
		"document_key": key,
	}
	event := bus.NewEvent(events.TaskDocumentChanged, "document-service", payload)
	if err := s.eventBus.Publish(publishCtx, events.TaskDocumentChanged, event); err != nil && s.logger != nil {
		s.logger.Warn("publish document changed event",
			zap.String("event_type", events.TaskDocumentChanged),
			zap.Error(err))
	}
}

// NewDocumentService creates a new DocumentService.
func NewDocumentService(repo docRepo, log *logger.Logger) *DocumentService {
	return &DocumentService{
		repo:                 repo,
		logger:               log.WithFields(zap.String("component", "document-service")),
		coalesceWindow:       defaultDocCoalesceWindow,
		createAttachmentFile: createDocumentAttachmentFile,
	}
}

// DocumentWriteProvenance is the explicit source of one document revision
// write. Every field is optional; an empty field is persisted as NULL and
// surfaced as Unknown/legacy. Provenance is supplied by the writer and is never
// inferred from timestamps or the task's current state.
type DocumentWriteProvenance struct {
	SourceTaskID         string
	SourceSessionID      string
	SourceWorkflowStepID string
}

// provenancePtr renders an empty provenance field as a nil pointer so it stores
// as SQL NULL rather than an empty string.
func provenancePtr(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// CreateOrUpdateDocument upserts the HEAD document and appends or coalesces a revision.
func (s *DocumentService) CreateOrUpdateDocument(
	ctx context.Context,
	taskID, key, docType, title, content, authorKind, authorName string,
) (*models.TaskDocument, error) {
	return s.CreateOrUpdateDocumentWithProvenance(
		ctx, taskID, key, docType, title, content, authorKind, authorName, DocumentWriteProvenance{},
	)
}

// CreateOrUpdateDocumentWithProvenance is CreateOrUpdateDocument with an
// explicit producing source recorded on a newly appended revision.
func (s *DocumentService) CreateOrUpdateDocumentWithProvenance(
	ctx context.Context,
	taskID, key, docType, title, content, authorKind, authorName string,
	provenance DocumentWriteProvenance,
) (*models.TaskDocument, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if key == "" {
		return nil, ErrDocumentKeyRequired
	}
	if key == models.TaskContractDocumentKey {
		return nil, ErrDocumentManaged
	}
	docType, title, authorKind, authorName = applyDocDefaults(docType, title, key, authorKind, authorName)

	existing, err := s.repo.GetDocument(ctx, taskID, key)
	if err != nil {
		return nil, fmt.Errorf("get document: %w", err)
	}
	head := buildDocHead(taskID, key, docType, title, content, authorKind, authorName, existing)

	latest, err := s.repo.GetLatestDocumentRevision(ctx, taskID, key)
	if err != nil {
		return nil, fmt.Errorf("get latest revision: %w", err)
	}

	now := time.Now().UTC()
	rev, coalesceID := s.buildDocRevision(taskID, key, title, content, authorKind, authorName, provenance, latest, now)

	if err := s.repo.WriteDocumentRevision(ctx, head, rev, coalesceID); err != nil {
		s.logger.Error("write document revision", zap.String("task_id", taskID), zap.String("key", key), zap.Error(err))
		return nil, err
	}
	s.publishDocumentChanged(ctx, taskID, key)

	// Reload HEAD to get DB-set timestamps.
	result, err := s.repo.GetDocument(ctx, taskID, key)
	if err != nil {
		return nil, fmt.Errorf("reload document: %w", err)
	}
	if result == nil {
		return head, nil
	}
	return result, nil
}

// applyDocDefaults fills in default values for optional document fields.
func applyDocDefaults(docType, title, key, authorKind, authorName string) (string, string, string, string) {
	if docType == "" {
		docType = "custom"
		if strings.HasPrefix(key, models.DocumentTypeHandoff) {
			docType = models.DocumentTypeHandoff
		}
	}
	if title == "" {
		title = key
	}
	if authorKind == "" {
		authorKind = createdByAgent
	}
	if authorName == "" {
		if authorKind == createdByAgent {
			authorName = "Agent"
		} else {
			authorName = "User"
		}
	}
	return docType, title, authorKind, authorName
}

// buildDocHead constructs the HEAD document, copying IDs and attachment fields from existing when present.
func buildDocHead(taskID, key, docType, title, content, authorKind, authorName string, existing *models.TaskDocument) *models.TaskDocument {
	head := &models.TaskDocument{
		TaskID:     taskID,
		Key:        key,
		Type:       docType,
		Title:      title,
		Content:    content,
		AuthorKind: authorKind,
		AuthorName: authorName,
	}
	if existing != nil {
		head.ID = existing.ID
		head.CreatedAt = existing.CreatedAt
		// Preserve attachment fields if not overriding content.
		if existing.Type == docTypeAttachment && docType == docTypeAttachment {
			head.Filename = existing.Filename
			head.MimeType = existing.MimeType
			head.SizeBytes = existing.SizeBytes
			head.DiskPath = existing.DiskPath
		}
	}
	return head
}

// buildDocRevision constructs the revision and returns a coalesceID when the latest revision
// was authored by the same author from the same source within the coalesce window.
func (s *DocumentService) buildDocRevision(
	taskID, key, title, content, authorKind, authorName string,
	provenance DocumentWriteProvenance,
	latest *models.TaskDocumentRevision,
	now time.Time,
) (*models.TaskDocumentRevision, *string) {
	rev := &models.TaskDocumentRevision{
		TaskID:               taskID,
		DocumentKey:          key,
		Title:                title,
		Content:              content,
		AuthorKind:           authorKind,
		AuthorName:           authorName,
		SourceTaskID:         provenancePtr(provenance.SourceTaskID),
		SourceSessionID:      provenancePtr(provenance.SourceSessionID),
		SourceWorkflowStepID: provenancePtr(provenance.SourceWorkflowStepID),
	}
	if !s.canDocCoalesce(latest, authorKind, authorName, provenance, now) {
		return rev, nil
	}
	rev.RevisionNumber = latest.RevisionNumber
	rev.AuthorKind = latest.AuthorKind
	rev.AuthorName = latest.AuthorName
	rev.CreatedAt = latest.CreatedAt
	return rev, &latest.ID
}

// GetDocument retrieves a document HEAD by task ID and key.
func (s *DocumentService) GetDocument(ctx context.Context, taskID, key string) (*models.TaskDocument, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if key == "" {
		return nil, ErrDocumentKeyRequired
	}
	if key == models.TaskContractDocumentKey {
		return s.contractDocument(ctx, taskID)
	}
	doc, err := s.repo.GetDocument(ctx, taskID, key)
	if err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, ErrDocumentNotFound
	}
	return doc, nil
}

// DeleteDocument removes a document and all its revisions.
func (s *DocumentService) DeleteDocument(ctx context.Context, taskID, key string) error {
	if taskID == "" {
		return ErrDocumentTaskRequired
	}
	if key == "" {
		return ErrDocumentKeyRequired
	}
	if key == models.TaskContractDocumentKey {
		return ErrDocumentManaged
	}
	existing, err := s.repo.GetDocument(ctx, taskID, key)
	if err != nil {
		return err
	}
	if existing == nil {
		return ErrDocumentNotFound
	}
	if err := s.repo.DeleteDocument(ctx, taskID, key); err != nil {
		return err
	}
	s.publishDocumentChanged(ctx, taskID, key)
	return nil
}

// ListDocuments returns all documents for a task.
func (s *DocumentService) ListDocuments(ctx context.Context, taskID string) ([]*models.TaskDocument, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	docs, err := s.repo.ListDocuments(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return appendContractDocument(ctx, s.repo, taskID, docs)
}

// ResolveReference returns metadata only when the named document belongs to
// the task and a persisted revision records the supplied producing session.
func (s *DocumentService) ResolveReference(ctx context.Context, taskID, sessionID, documentID string) (string, string, error) {
	if taskID == "" || sessionID == "" || documentID == "" {
		return "", "", ErrDocumentNotFound
	}
	sessionReader, ok := s.repo.(interface {
		GetTaskSession(context.Context, string) (*models.TaskSession, error)
	})
	if !ok {
		return "", "", ErrDocumentNotFound
	}
	session, err := sessionReader.GetTaskSession(ctx, sessionID)
	if err != nil || session == nil || session.TaskID != taskID {
		return "", "", ErrDocumentNotFound
	}
	documents, err := s.repo.ListDocuments(ctx, taskID)
	if err != nil {
		return "", "", err
	}
	for _, doc := range documents {
		if doc == nil || doc.ID != documentID {
			continue
		}
		revisions, err := s.repo.ListDocumentRevisions(ctx, taskID, doc.Key, 0)
		if err != nil {
			return "", "", err
		}
		for _, revision := range revisions {
			if revision != nil && revision.SourceTaskID != nil && *revision.SourceTaskID == taskID &&
				revision.SourceSessionID != nil && *revision.SourceSessionID == sessionID {
				return doc.Key, doc.Title, nil
			}
		}
		return "", "", ErrDocumentNotFound
	}
	return "", "", ErrDocumentNotFound
}

// ListRevisions returns revision history for a document, newest-first.
func (s *DocumentService) ListRevisions(ctx context.Context, taskID, key string, limit int) ([]*models.TaskDocumentRevision, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if key == "" {
		return nil, ErrDocumentKeyRequired
	}
	return s.repo.ListDocumentRevisions(ctx, taskID, key, limit)
}

// GetLatestDocumentRevision returns the newest revision for a document, or nil
// when no revisions exist, without loading the rest of the history.
func (s *DocumentService) GetLatestDocumentRevision(ctx context.Context, taskID, key string) (*models.TaskDocumentRevision, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if key == "" {
		return nil, ErrDocumentKeyRequired
	}
	return s.repo.GetLatestDocumentRevision(ctx, taskID, key)
}

// GetRevision returns one revision by ID after confirming it belongs to the
// supplied task and document key.
func (s *DocumentService) GetRevision(ctx context.Context, taskID, key, revisionID string) (*models.TaskDocumentRevision, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if key == "" {
		return nil, ErrDocumentKeyRequired
	}
	if revisionID == "" {
		return nil, ErrDocumentNotFound
	}
	rev, err := s.repo.GetDocumentRevision(ctx, revisionID)
	if err != nil || rev == nil || rev.TaskID != taskID || rev.DocumentKey != key {
		return nil, ErrDocumentNotFound
	}
	return rev, nil
}

// GetRevisionByNumber returns one revision by its document revision number.
func (s *DocumentService) GetRevisionByNumber(ctx context.Context, taskID, key string, number int) (*models.TaskDocumentRevision, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if key == "" {
		return nil, ErrDocumentKeyRequired
	}
	if number <= 0 {
		return nil, ErrDocumentNotFound
	}
	revisions, err := s.repo.ListDocumentRevisions(ctx, taskID, key, 0)
	if err != nil {
		return nil, err
	}
	for _, rev := range revisions {
		if rev != nil && rev.RevisionNumber == number {
			return rev, nil
		}
	}
	return nil, ErrDocumentNotFound
}

// ListRevisionsPage returns one bounded, cursor-paginated page of revision
// history, newest-first. beforeRevisionNumber is exclusive: pass the smallest
// revision_number already seen to fetch the next page, or 0 for the first page.
func (s *DocumentService) ListRevisionsPage(ctx context.Context, taskID, key string, beforeRevisionNumber, limit int) ([]*models.TaskDocumentRevision, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if key == "" {
		return nil, ErrDocumentKeyRequired
	}
	return s.repo.ListDocumentRevisionsBefore(ctx, taskID, key, beforeRevisionNumber, NormalizeDocumentRevisionPageSize(limit))
}

// RevertDocument creates a new revision whose content mirrors the target revision.
func (s *DocumentService) RevertDocument(ctx context.Context, taskID, key, revisionID string) (*models.TaskDocumentRevision, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if key == "" {
		return nil, ErrDocumentKeyRequired
	}
	if revisionID == "" {
		return nil, errors.New("revision_id is required")
	}

	target, err := s.repo.GetDocumentRevision(ctx, revisionID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, ErrDocumentNotFound
	}
	if target.TaskID != taskID || target.DocumentKey != key {
		return nil, errors.New("revision does not belong to the given document")
	}

	existing, err := s.repo.GetDocument(ctx, taskID, key)
	if err != nil {
		return nil, err
	}
	head := &models.TaskDocument{
		TaskID:     taskID,
		Key:        key,
		Title:      target.Title,
		Content:    target.Content,
		AuthorKind: "user",
		AuthorName: "User",
	}
	if existing != nil {
		head.ID = existing.ID
		head.Type = existing.Type
		head.CreatedAt = existing.CreatedAt
	}

	targetID := target.ID
	rev := &models.TaskDocumentRevision{
		TaskID:             taskID,
		DocumentKey:        key,
		Title:              target.Title,
		Content:            target.Content,
		AuthorKind:         "user",
		AuthorName:         "User",
		RevertOfRevisionID: &targetID,
	}

	if err := s.repo.WriteDocumentRevision(ctx, head, rev, nil); err != nil {
		return nil, err
	}
	s.publishDocumentChanged(ctx, taskID, key)
	return rev, nil
}

// UploadAttachment stores a binary attachment on disk and creates/updates the HEAD document.
// basePath is the root directory for attachment storage (e.g., the workspace data dir).
func (s *DocumentService) UploadAttachment(
	ctx context.Context,
	taskID, key, filename, mimeType string,
	data []byte,
	basePath string,
) (*models.TaskDocument, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if key == "" {
		return nil, ErrDocumentKeyRequired
	}
	if key == models.TaskContractDocumentKey {
		return nil, ErrDocumentManaged
	}
	if err := safePathComponent(taskID); err != nil {
		return nil, err
	}
	if err := safePathComponent(key); err != nil {
		return nil, err
	}
	if int64(len(data)) > maxAttachmentBytes {
		return nil, ErrAttachmentTooLarge
	}

	ext := filepath.Ext(filename)
	if strings.ContainsAny(ext, "/\\\x00") {
		return nil, ErrInvalidPathComponent
	}
	existing, err := s.repo.GetDocument(ctx, taskID, key)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(basePath, "attachments", filepath.Base(taskID))
	diskPath, err := s.prepareAttachmentFile(dir, data)
	if err != nil {
		return nil, err
	}

	head := &models.TaskDocument{
		TaskID:     taskID,
		Key:        key,
		Type:       docTypeAttachment,
		Title:      filename,
		Content:    "",
		AuthorKind: "user",
		AuthorName: "User",
		Filename:   filename,
		MimeType:   mimeType,
		SizeBytes:  int64(len(data)),
		DiskPath:   diskPath,
	}
	if existing != nil {
		head.ID = existing.ID
		head.CreatedAt = existing.CreatedAt
	}

	if err := s.publishAttachment(ctx, head, existing == nil); err != nil {
		s.logger.Warn("attachment publication failed; candidate retained", zap.Error(err))
		return nil, err
	}
	s.publishDocumentChanged(ctx, taskID, key)
	return head, nil
}

// DownloadAttachment returns the disk path and document metadata for an attachment.
func (s *DocumentService) DownloadAttachment(ctx context.Context, taskID, key string) (string, *models.TaskDocument, error) {
	doc, err := s.GetDocument(ctx, taskID, key)
	if err != nil {
		return "", nil, err
	}
	if doc.Type != docTypeAttachment {
		return "", nil, errors.New("document is not an attachment")
	}
	if doc.DiskPath == "" {
		return "", nil, errors.New("attachment has no disk path")
	}
	return doc.DiskPath, doc, nil
}

func (s *DocumentService) canDocCoalesce(
	latest *models.TaskDocumentRevision,
	authorKind, authorName string,
	provenance DocumentWriteProvenance,
	now time.Time,
) bool {
	if latest == nil {
		return false
	}
	if latest.RevertOfRevisionID != nil {
		return false
	}
	if latest.AuthorKind != authorKind || latest.AuthorName != authorName {
		return false
	}
	// A write from a different producing source must append its own revision
	// rather than merge into a row whose provenance describes another session.
	if !docRevisionSourceMatches(latest, provenance) {
		return false
	}
	if s.coalesceWindow <= 0 {
		return false
	}
	return now.Sub(latest.UpdatedAt) < s.coalesceWindow
}

// docRevisionSourceMatches reports whether the latest revision was produced by
// the same explicit source an incoming write declares. Legacy nil provenance on
// either side matches only another all-nil write.
func docRevisionSourceMatches(latest *models.TaskDocumentRevision, provenance DocumentWriteProvenance) bool {
	return ptrMatchesProvenance(latest.SourceTaskID, provenance.SourceTaskID) &&
		ptrMatchesProvenance(latest.SourceSessionID, provenance.SourceSessionID) &&
		ptrMatchesProvenance(latest.SourceWorkflowStepID, provenance.SourceWorkflowStepID)
}

func ptrMatchesProvenance(stored *string, incoming string) bool {
	if stored == nil {
		return incoming == ""
	}
	return *stored == incoming
}
