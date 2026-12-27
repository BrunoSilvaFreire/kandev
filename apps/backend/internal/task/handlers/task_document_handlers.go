package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kandev/kandev/internal/authz"
	"github.com/kandev/kandev/internal/task/dto"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/service"
	ws "github.com/kandev/kandev/pkg/websocket"
)

const maxCatalogQueryRunes = 256

type taskDocumentCatalogRequest struct {
	TaskID string `json:"task_id"`
	Query  string `json:"query,omitempty"`
}

type taskDocumentCatalogResponse struct {
	Groups           []dto.TaskDocumentCatalogGroupDTO `json:"groups"`
	ContentMatchKeys *[]string                         `json:"content_match_keys,omitempty"`
}

// documentSessionResolver memoizes scoped session reads for one catalog or
// document request so repeated rows from the same source session share one
// authorization lookup.
type documentSessionResolver struct {
	ctx      context.Context
	service  *service.Service
	sessions map[string]*models.TaskSession
}

func newDocumentSessionResolver(ctx context.Context, svc *service.Service) *documentSessionResolver {
	return &documentSessionResolver{ctx: ctx, service: svc, sessions: make(map[string]*models.TaskSession)}
}

func (r *documentSessionResolver) session(sessionID string) *models.TaskSession {
	if r.service == nil || sessionID == "" {
		return nil
	}
	if cached, ok := r.sessions[sessionID]; ok {
		return cached
	}
	session, err := r.service.GetTaskSession(r.ctx, sessionID)
	if err != nil || session == nil {
		r.sessions[sessionID] = nil
		return nil
	}
	r.sessions[sessionID] = session
	return session
}

func (r *documentSessionResolver) projectEntry(entry *service.DocumentCatalogEntry) {
	if entry.SourceSessionID == nil {
		entry.SourceTaskID = nil
		return
	}
	session := r.session(*entry.SourceSessionID)
	if session == nil || session.TaskID == "" {
		entry.SourceTaskID = nil
		return
	}
	if entry.IsPlan {
		// Plan rows derive the producing task from the recorded session row,
		// never from the viewed task or current session.
		taskID := session.TaskID
		entry.SourceTaskID = &taskID
		return
	}
	if entry.SourceTaskID == nil || *entry.SourceTaskID != session.TaskID {
		entry.SourceTaskID = nil
	}
}

func (r *documentSessionResolver) projectDetail(detail *dto.TaskDocumentDetailDTO, isPlan bool) {
	if detail.SourceSessionID == nil {
		detail.SourceTaskID = nil
		return
	}
	session := r.session(*detail.SourceSessionID)
	if session == nil || session.TaskID == "" {
		detail.SourceTaskID = nil
		return
	}
	if isPlan {
		taskID := session.TaskID
		detail.SourceTaskID = &taskID
		return
	}
	if detail.SourceTaskID == nil || *detail.SourceTaskID != session.TaskID {
		detail.SourceTaskID = nil
	}
}

func (r *documentSessionResolver) projectRevision(rev *dto.TaskDocumentRevisionDTO, isPlan bool) {
	if rev == nil {
		return
	}
	if rev.SourceSessionID == nil {
		rev.SourceTaskID = nil
		return
	}
	session := r.session(*rev.SourceSessionID)
	if session == nil || session.TaskID == "" {
		rev.SourceTaskID = nil
		return
	}
	if isPlan {
		taskID := session.TaskID
		rev.SourceTaskID = &taskID
		return
	}
	if rev.SourceTaskID == nil || *rev.SourceTaskID != session.TaskID {
		rev.SourceTaskID = nil
	}
}

func (h *TaskHandlers) authorizeDocumentTask(ctx context.Context, taskID string) bool {
	if h.service == nil {
		return false
	}
	if err := h.service.AuthorizeTaskScope(ctx, taskID, authz.ScopeWorkspaceRead); err != nil {
		return false
	}
	task, err := h.service.GetTask(ctx, taskID)
	return err == nil && task != nil
}

// wsListTaskDocumentsCatalog returns the metadata-only merged catalog of the
// authoritative Plan and general task documents, grouped by the producing
// session of each entry's latest revision. A nonempty query also returns the
// keys whose current saved head body contains the literal query.
func (h *TaskHandlers) wsListTaskDocumentsCatalog(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req taskDocumentCatalogRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if req.TaskID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id is required", nil)
	}
	query := strings.TrimSpace(req.Query)
	if utf8.RuneCountInString(query) > maxCatalogQueryRunes {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "query must be at most 256 characters", nil)
	}
	if !h.authorizeDocumentTask(ctx, req.TaskID) {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Task documents unavailable", nil)
	}
	if h.documentCatalog == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "document catalog is unavailable", nil)
	}
	result, err := h.documentCatalog.CatalogWithOptions(ctx, req.TaskID, service.DocumentCatalogOptions{Query: query})
	if err != nil {
		return documentError(msg, err, "Failed to list task documents")
	}
	resolver := newDocumentSessionResolver(ctx, h.service)
	groups := make([]dto.TaskDocumentCatalogGroupDTO, 0, len(result.Groups))
	for _, group := range result.Groups {
		entries := make([]service.DocumentCatalogEntry, len(group.Entries))
		copy(entries, group.Entries)
		for i := range entries {
			resolver.projectEntry(&entries[i])
		}
		groups = append(groups, dto.DocumentCatalogGroupFromService(service.DocumentCatalogGroup{
			SessionID: group.SessionID,
			Entries:   entries,
		}))
	}
	resp := taskDocumentCatalogResponse{Groups: groups}
	if query != "" {
		keys := result.ContentMatchKeys
		if keys == nil {
			keys = []string{}
		}
		resp.ContentMatchKeys = &keys
	}
	return ws.NewResponse(msg.ID, msg.Action, resp)
}

func (h *TaskHandlers) wsResolveTaskDocumentReference(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		TaskID     string `json:"task_id"`
		SessionID  string `json:"session_id"`
		DocumentID string `json:"document_id"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload", nil)
	}
	if h.documentService == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Document reference unavailable", nil)
	}
	if h.service == nil || h.service.AuthorizeTaskScope(ctx, req.TaskID, authz.ScopeWorkspaceRead) != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Document reference unavailable", nil)
	}
	key, title, err := h.documentService.ResolveReference(ctx, req.TaskID, req.SessionID, req.DocumentID)
	if err != nil {
		// Keep missing, inaccessible, and provenance-mismatched references alike.
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Document reference unavailable", nil)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]string{"key": key, "title": title})
}

type taskDocumentSourceMessageRequest struct {
	TaskID         string `json:"task_id"`
	Key            string `json:"key"`
	RevisionID     string `json:"revision_id,omitempty"`
	RevisionNumber int    `json:"revision_number,omitempty"`
}

type artifactSourceRevision struct {
	SessionID    string
	SourceTaskID string
	TargetTaskID string
	PublishedAt  time.Time
}

// wsResolveTaskDocumentSourceMessage locates the producing session's tool
// invocation that published a saved document or plan revision. Authorization
// covers both the viewed task and the recorded source session; unavailable or
// mismatched provenance stays indistinguishable from a missing message.
func (h *TaskHandlers) wsResolveTaskDocumentSourceMessage(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req taskDocumentSourceMessageRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if req.TaskID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id is required", nil)
	}
	if req.Key == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "key is required", nil)
	}
	if h.service == nil || h.service.AuthorizeTaskScope(ctx, req.TaskID, authz.ScopeWorkspaceRead) != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Task documents unavailable", nil)
	}
	isPlan := req.Key == service.PlanDocumentKey
	rev, err := h.resolveArtifactSourceRevision(ctx, req, isPlan)
	if err != nil {
		return sourceMessageError(msg, err)
	}
	session, err := h.service.GetTaskSession(ctx, rev.SessionID)
	if err != nil || session == nil || session.TaskID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Source message unavailable", nil)
	}
	if rev.SourceTaskID != "" && session.TaskID != rev.SourceTaskID {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Source message unavailable", nil)
	}
	message, err := h.service.ResolveArtifactPublishMessage(ctx, service.ArtifactPublishMessageRequest{
		SessionID:     session.ID,
		SessionTaskID: session.TaskID,
		TargetTaskID:  rev.TargetTaskID,
		DocumentKey:   req.Key,
		IsPlan:        isPlan,
		PublishedAt:   rev.PublishedAt,
	})
	if err != nil {
		return sourceMessageError(msg, err)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]string{
		"message_id": message.ID,
		"session_id": session.ID,
		"task_id":    session.TaskID,
	})
}

func (h *TaskHandlers) resolveArtifactSourceRevision(
	ctx context.Context,
	req taskDocumentSourceMessageRequest,
	isPlan bool,
) (artifactSourceRevision, error) {
	if isPlan {
		return h.resolvePlanSourceRevision(ctx, req)
	}
	return h.resolveDocumentSourceRevision(ctx, req)
}

func (h *TaskHandlers) resolvePlanSourceRevision(
	ctx context.Context,
	req taskDocumentSourceMessageRequest,
) (artifactSourceRevision, error) {
	if h.planService == nil {
		return artifactSourceRevision{}, service.ErrRevisionNotFound
	}
	var (
		rev *models.TaskPlanRevision
		err error
	)
	switch {
	case req.RevisionID != "":
		rev, err = h.planService.GetRevision(ctx, req.RevisionID)
		if err == nil && rev != nil && rev.TaskID != req.TaskID {
			return artifactSourceRevision{}, service.ErrRevisionNotFound
		}
	case req.RevisionNumber > 0:
		rev, err = h.findPlanRevisionByNumber(ctx, req.TaskID, req.RevisionNumber)
	default:
		rev, err = h.planService.GetLatestRevision(ctx, req.TaskID)
	}
	if err != nil || rev == nil || rev.AuthorSessionID == "" {
		if err != nil {
			return artifactSourceRevision{}, err
		}
		return artifactSourceRevision{}, service.ErrArtifactSourceMessageNotFound
	}
	return artifactSourceRevision{
		SessionID:    rev.AuthorSessionID,
		TargetTaskID: rev.TaskID,
		PublishedAt:  rev.UpdatedAt,
	}, nil
}

func (h *TaskHandlers) findPlanRevisionByNumber(
	ctx context.Context,
	taskID string,
	number int,
) (*models.TaskPlanRevision, error) {
	revisions, err := h.planService.ListRevisions(ctx, taskID)
	if err != nil {
		return nil, err
	}
	for _, rev := range revisions {
		if rev != nil && rev.RevisionNumber == number {
			return rev, nil
		}
	}
	return nil, service.ErrRevisionNotFound
}

func (h *TaskHandlers) resolveDocumentSourceRevision(
	ctx context.Context,
	req taskDocumentSourceMessageRequest,
) (artifactSourceRevision, error) {
	if h.documentService == nil {
		return artifactSourceRevision{}, service.ErrDocumentNotFound
	}
	var (
		rev *models.TaskDocumentRevision
		err error
	)
	switch {
	case req.RevisionID != "":
		rev, err = h.documentService.GetRevision(ctx, req.TaskID, req.Key, req.RevisionID)
	case req.RevisionNumber > 0:
		rev, err = h.documentService.GetRevisionByNumber(ctx, req.TaskID, req.Key, req.RevisionNumber)
	default:
		rev, err = h.documentService.GetLatestDocumentRevision(ctx, req.TaskID, req.Key)
	}
	if err != nil || rev == nil {
		if err != nil {
			return artifactSourceRevision{}, err
		}
		return artifactSourceRevision{}, service.ErrDocumentNotFound
	}
	if rev.SourceSessionID == nil || *rev.SourceSessionID == "" ||
		rev.SourceTaskID == nil || *rev.SourceTaskID == "" {
		return artifactSourceRevision{}, service.ErrArtifactSourceMessageNotFound
	}
	return artifactSourceRevision{
		SessionID:    *rev.SourceSessionID,
		SourceTaskID: *rev.SourceTaskID,
		TargetTaskID: rev.TaskID,
		PublishedAt:  rev.UpdatedAt,
	}, nil
}

func sourceMessageError(msg *ws.Message, err error) (*ws.Message, error) {
	switch {
	case errors.Is(err, service.ErrArtifactSourceMessageNotFound),
		errors.Is(err, service.ErrDocumentNotFound),
		errors.Is(err, service.ErrRevisionNotFound),
		errors.Is(err, service.ErrTaskIDRequired),
		errors.Is(err, service.ErrDocumentTaskRequired),
		errors.Is(err, service.ErrDocumentKeyRequired):
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Source message unavailable", nil)
	default:
		return documentError(msg, err, "Failed to resolve source message")
	}
}

// wsGetTaskDocument returns a selected document's content plus the latest
// revision's provenance. The synthetic Plan key resolves through the plan
// service so the Plan panel keeps one authoritative source.
func (h *TaskHandlers) wsGetTaskDocument(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		TaskID string `json:"task_id"`
		Key    string `json:"key"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if req.TaskID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id is required", nil)
	}
	if req.Key == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "key is required", nil)
	}
	if h.service == nil || h.service.AuthorizeTaskScope(ctx, req.TaskID, authz.ScopeWorkspaceRead) != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Task documents unavailable", nil)
	}

	if req.Key == service.PlanDocumentKey {
		return h.taskDocumentPlanDetail(ctx, msg, req.TaskID)
	}
	if h.documentService == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "document service is unavailable", nil)
	}
	doc, err := h.documentService.GetDocument(ctx, req.TaskID, req.Key)
	if err != nil {
		if errors.Is(err, service.ErrDocumentNotFound) {
			return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Document not found", nil)
		}
		return documentError(msg, err, "Failed to get task document")
	}
	latest, err := h.latestDocumentRevision(ctx, req.TaskID, req.Key)
	if err != nil {
		return documentError(msg, err, "Failed to get task document")
	}
	detail := dto.DocumentDetailFromModels(doc, latest)
	resolver := newDocumentSessionResolver(ctx, h.service)
	resolver.projectDetail(&detail, false)
	return ws.NewResponse(msg.ID, msg.Action, detail)
}

func (h *TaskHandlers) taskDocumentPlanDetail(ctx context.Context, msg *ws.Message, taskID string) (*ws.Message, error) {
	if h.planService == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "plan service is unavailable", nil)
	}
	plan, err := h.planService.GetPlan(ctx, taskID)
	if err != nil {
		return documentError(msg, err, "Failed to get task plan")
	}
	if plan == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Plan not found", nil)
	}
	latest, err := h.planService.GetLatestRevision(ctx, taskID)
	if err != nil {
		return documentError(msg, err, "Failed to get task plan")
	}
	detail := dto.PlanDetailFromModel(plan, latest)
	resolver := newDocumentSessionResolver(ctx, h.service)
	resolver.projectDetail(&detail, true)
	return ws.NewResponse(msg.ID, msg.Action, detail)
}

// latestDocumentRevision returns the newest revision for a general document,
// or nil when none exist.
func (h *TaskHandlers) latestDocumentRevision(ctx context.Context, taskID, key string) (*models.TaskDocumentRevision, error) {
	return h.documentService.GetLatestDocumentRevision(ctx, taskID, key)
}

// wsListTaskDocumentRevisions returns one bounded, cursor-paginated page of
// revision metadata (newest-first) without bodies. The synthetic Plan key
// resolves through the plan service. before_revision is exclusive and lets a
// caller page backward; limit is clamped server-side.
func (h *TaskHandlers) wsListTaskDocumentRevisions(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req struct {
		TaskID         string `json:"task_id"`
		Key            string `json:"key"`
		Limit          int    `json:"limit"`
		BeforeRevision int    `json:"before_revision"`
	}
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	if req.TaskID == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "task_id is required", nil)
	}
	if req.Key == "" {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, "key is required", nil)
	}
	if h.service == nil || h.service.AuthorizeTaskScope(ctx, req.TaskID, authz.ScopeWorkspaceRead) != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Task documents unavailable", nil)
	}
	limit := service.NormalizeDocumentRevisionPageSize(req.Limit)
	if req.Key == service.PlanDocumentKey {
		return h.taskDocumentPlanRevisions(ctx, msg, req.TaskID, req.BeforeRevision, limit)
	}
	if h.documentService == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "document service is unavailable", nil)
	}
	revisions, err := h.documentService.ListRevisionsPage(ctx, req.TaskID, req.Key, req.BeforeRevision, limit)
	if err != nil {
		return documentError(msg, err, "Failed to list task document revisions")
	}
	resolver := newDocumentSessionResolver(ctx, h.service)
	out := make([]*dto.TaskDocumentRevisionDTO, 0, len(revisions))
	for _, rev := range revisions {
		item := dto.TaskDocumentRevisionFromModel(rev, false)
		resolver.projectRevision(item, false)
		out = append(out, item)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{"revisions": out})
}

func (h *TaskHandlers) taskDocumentPlanRevisions(ctx context.Context, msg *ws.Message, taskID string, beforeRevision, limit int) (*ws.Message, error) {
	if h.planService == nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "plan service is unavailable", nil)
	}
	revisions, err := h.planService.ListRevisions(ctx, taskID)
	if err != nil {
		return documentError(msg, err, "Failed to list task plan revisions")
	}
	// Plan revisions are loaded newest-first; apply the same exclusive cursor
	// and server-side page bound the general document path uses.
	page := make([]*models.TaskPlanRevision, 0, limit)
	for _, rev := range revisions {
		if beforeRevision > 0 && rev.RevisionNumber >= beforeRevision {
			continue
		}
		page = append(page, rev)
		if len(page) >= limit {
			break
		}
	}
	resolver := newDocumentSessionResolver(ctx, h.service)
	out := make([]*dto.TaskDocumentRevisionDTO, 0, len(page))
	for _, rev := range page {
		item := dto.TaskDocumentRevisionFromPlanRevision(rev, false)
		resolver.projectRevision(item, true)
		out = append(out, item)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]interface{}{"revisions": out})
}

func documentError(msg *ws.Message, err error, message string) (*ws.Message, error) {
	return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, message+": "+err.Error(), nil)
}
