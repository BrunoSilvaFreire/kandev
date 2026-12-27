// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: the rules for changing a task contract, reconciling handoffs and
// refusing to start work from a stale handoff.
// Connections: storage in repository/sqlite/task_contract.go; MCP tools in
// mcp/handlers/task_contract.go; UI actions in task/handlers.
// Caveats: a verified constraint stores the message's own characters, never
// the caller's. Confirming and retiring belong to the user and have no MCP tool.

package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kandev/kandev/internal/sysprompt"
	"github.com/kandev/kandev/internal/task/contractview"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/plancomments"
	"github.com/kandev/kandev/internal/task/repository"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
)

// Refusals. The text before the colon is a stable code callers can match.
var (
	ErrDocumentManaged              = errors.New("document_managed: use the contract tools")
	ErrConstraintTextMismatch       = errors.New("constraint_text_mismatch: the text is not in the cited message")
	ErrConstraintOriginNotUser      = errors.New("constraint_origin_not_user: the cited message was not sent by the user to this task")
	ErrAuthorizationSourceInvalid   = errors.New("authorization_source_invalid: source_id must be a message the user sent to this task")
	ErrContractInputInvalid         = errors.New("contract_input_invalid")
	ErrHandoffReconciliationInvalid = errors.New("handoff_reconciliation_invalid")
	errContractsUnavailable         = errors.New("task contracts are unavailable in this repository")
)

const maxContractTextBytes = 16 * 1024

// contractMessageReader is the message lookup a cited source needs.
type contractMessageReader interface {
	GetMessage(ctx context.Context, id string) (*models.Message, error)
	GetTaskSession(ctx context.Context, id string) (*models.TaskSession, error)
}

func (s *DocumentService) contracts() (repository.TaskContractRepository, error) {
	repo, ok := s.repo.(repository.TaskContractRepository)
	if !ok {
		return nil, errContractsUnavailable
	}
	return repo, nil
}

// GetContract returns the contract with its live state.
func (s *DocumentService) GetContract(ctx context.Context, taskID string) (*models.TaskContractView, error) {
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	repo, err := s.contracts()
	if err != nil {
		return nil, err
	}
	return repo.GetTaskContractView(ctx, taskID)
}

func contractHead(view *models.TaskContractView) *models.TaskDocument {
	return &models.TaskDocument{
		ID: models.TaskContractDocumentKey + ":" + view.TaskID, TaskID: view.TaskID,
		Key: models.TaskContractDocumentKey, Type: "contract", Title: "Task contract",
		Content: contractview.Render(view), AuthorKind: "system", AuthorName: "Kandev",
		CreatedAt: view.CreatedAt, UpdatedAt: view.UpdatedAt,
	}
}

func (s *DocumentService) contractDocument(ctx context.Context, taskID string) (*models.TaskDocument, error) {
	view, err := s.GetContract(ctx, taskID)
	if errors.Is(err, errContractsUnavailable) {
		return nil, ErrDocumentNotFound
	}
	if err != nil {
		return nil, err
	}
	return contractHead(view), nil
}

// appendContractDocument adds the rendered contract to a document list when the
// task has one stored.
func appendContractDocument(ctx context.Context, store any, taskID string, docs []*models.TaskDocument) ([]*models.TaskDocument, error) {
	reader, ok := store.(contractview.ViewReader)
	if !ok {
		return docs, nil
	}
	view, err := reader.GetTaskContractView(ctx, taskID)
	if errors.Is(err, repository.ErrTaskNotFound) {
		return docs, nil
	}
	if err != nil {
		return nil, err
	}
	if view.Revision == 0 {
		return docs, nil
	}
	return append(docs, contractHead(view)), nil
}

// AddConstraintInput is one instruction to record.
type AddConstraintInput struct {
	TaskID           string
	Text             string
	MessageID        string
	ClaimedSource    string
	ExpectedRevision int
}

// AddConstraint records an instruction. With a message it must be a quote of
// what the user wrote; without one it is stored as unverified.
func (s *DocumentService) AddConstraint(ctx context.Context, in AddConstraintInput) (*models.TaskContractView, error) {
	repo, err := s.contracts()
	if err != nil {
		return nil, err
	}
	if in.TaskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	text := strings.TrimSpace(in.Text)
	if text == "" || len(text) > maxContractTextBytes {
		return nil, fmt.Errorf("%w: text must have 1 to %d bytes", ErrContractInputInvalid, maxContractTextBytes)
	}
	constraint := &models.TaskContractConstraint{
		TaskID: in.TaskID, Text: text, OriginState: models.ConstraintOriginUnverified,
		ClaimedSource: strings.TrimSpace(in.ClaimedSource),
	}
	if in.MessageID != "" {
		message, err := s.userMessage(ctx, in.TaskID, in.MessageID)
		if err != nil {
			return nil, err
		}
		if message == nil {
			return nil, ErrConstraintOriginNotUser
		}
		quote, ok := quoteFrom(sysprompt.StripSystemContent(message.Content), text)
		if !ok {
			return nil, ErrConstraintTextMismatch
		}
		at := message.CreatedAt.UTC()
		constraint.Text, constraint.OriginState = quote, models.ConstraintOriginVerified
		constraint.MessageID, constraint.MessageAt, constraint.ClaimedSource = message.ID, &at, ""
	}
	_, err = repo.AddContractConstraint(ctx, constraint, in.ExpectedRevision)
	return s.contractChanged(ctx, in.TaskID, err)
}

// RecordAuthorization stores what the user allowed or denied, citing the
// message that says so.
func (s *DocumentService) RecordAuthorization(ctx context.Context, in models.TaskContractAuthorization, expectedRevision int) (*models.TaskContractView, error) {
	repo, err := s.contracts()
	if err != nil {
		return nil, err
	}
	if in.TaskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	if !slices.Contains(models.ContractAuthorizationKinds, in.Kind) {
		return nil, fmt.Errorf("%w: kind must be one of %s", ErrContractInputInvalid, strings.Join(models.ContractAuthorizationKinds, ", "))
	}
	if in.Decision != models.ContractDecisionAllowed && in.Decision != models.ContractDecisionDenied {
		return nil, fmt.Errorf("%w: decision must be allowed or denied", ErrContractInputInvalid)
	}
	if in.Scope = strings.TrimSpace(in.Scope); len(in.Scope) > maxContractTextBytes {
		return nil, fmt.Errorf("%w: scope is too long", ErrContractInputInvalid)
	}
	message, err := s.userMessage(ctx, in.TaskID, in.SourceID)
	if err != nil {
		return nil, err
	}
	if message == nil {
		return nil, ErrAuthorizationSourceInvalid
	}
	_, err = repo.RecordContractAuthorization(ctx, &in, expectedRevision)
	return s.contractChanged(ctx, in.TaskID, err)
}

// SetResumePoint replaces where the next agent continues.
func (s *DocumentService) SetResumePoint(ctx context.Context, taskID, resumePoint, sessionID string, expectedRevision int) (*models.TaskContractView, error) {
	repo, err := s.contracts()
	if err != nil {
		return nil, err
	}
	if taskID == "" {
		return nil, ErrDocumentTaskRequired
	}
	resumePoint = strings.TrimSpace(resumePoint)
	if resumePoint == "" || len(resumePoint) > maxContractTextBytes {
		return nil, fmt.Errorf("%w: resume_point must have 1 to %d bytes", ErrContractInputInvalid, maxContractTextBytes)
	}
	_, err = repo.SetContractResumePoint(ctx, taskID, resumePoint, sessionID, expectedRevision)
	return s.contractChanged(ctx, taskID, err)
}

// ConfirmConstraint is the user's confirmation of an unverified constraint.
func (s *DocumentService) ConfirmConstraint(ctx context.Context, taskID, constraintID string, expectedRevision int) (*models.TaskContractView, error) {
	repo, err := s.contracts()
	if err != nil {
		return nil, err
	}
	_, err = repo.ConfirmContractConstraint(ctx, taskID, constraintID, expectedRevision)
	return s.contractChanged(ctx, taskID, err)
}

// RetireConstraint is the user taking a constraint out of force.
func (s *DocumentService) RetireConstraint(ctx context.Context, taskID, constraintID string, expectedRevision int) (*models.TaskContractView, error) {
	repo, err := s.contracts()
	if err != nil {
		return nil, err
	}
	_, err = repo.RetireContractConstraint(ctx, taskID, constraintID, expectedRevision)
	return s.contractChanged(ctx, taskID, err)
}

func (s *DocumentService) contractChanged(ctx context.Context, taskID string, err error) (*models.TaskContractView, error) {
	if err != nil {
		return nil, err
	}
	s.publishDocumentChanged(ctx, taskID, models.TaskContractDocumentKey)
	return s.GetContract(ctx, taskID)
}

// userMessage returns the message when the user sent it to this task, and nil
// when it is missing, belongs elsewhere or came from an agent or a workflow.
func (s *DocumentService) userMessage(ctx context.Context, taskID, messageID string) (*models.Message, error) {
	return userMessageIn(ctx, s.repo, taskID, messageID)
}

func userMessageIn(ctx context.Context, repo any, taskID, messageID string) (*models.Message, error) {
	reader, ok := repo.(contractMessageReader)
	if !ok {
		return nil, errContractsUnavailable
	}
	message, err := reader.GetMessage(ctx, strings.TrimSpace(messageID))
	if err != nil || message == nil {
		return nil, nil //nolint:nilerr // An unreadable message cannot support a claim.
	}
	session, err := reader.GetTaskSession(ctx, message.TaskSessionID)
	if err != nil || session == nil || session.TaskID != taskID || !sentByClient(message) {
		return nil, nil //nolint:nilerr // Same: no proof, no claim.
	}
	return message, nil
}

// sentByClient mirrors message_origin in harness-recall's Kandev parser: only a
// message that came in through the client API, and that no agent or workflow
// step sent, counts as the user's.
func sentByClient(message *models.Message) bool {
	if message.AuthorType != models.MessageAuthorUser {
		return false
	}
	for _, key := range []string{"sender_task_id", "auto_start", "workflow_auto_start"} {
		if metadataTruthy(message.Metadata[key]) {
			return false
		}
	}
	return metadataTruthy(message.Metadata[plancomments.MetadataClientMessageFingerprint])
}

func metadataTruthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	}
	return true
}

// quoteFrom finds text in source while treating any run of whitespace as one
// space, and returns the source's own characters.
func quoteFrom(source, text string) (string, bool) {
	normalized, offsets := collapseWhitespace(source)
	needle, _ := collapseWhitespace(text)
	if needle == "" {
		return "", false
	}
	at := strings.Index(normalized, needle)
	if at < 0 {
		return "", false
	}
	last := at + len(needle) - 1
	return source[offsets[at] : offsets[last]+1], true
}

// collapseWhitespace trims and collapses whitespace. offsets maps each output
// byte to its byte in the input.
func collapseWhitespace(value string) (string, []int) {
	out := make([]byte, 0, len(value))
	offsets := make([]int, 0, len(value))
	pending := -1
	for i, r := range value {
		if unicode.IsSpace(r) {
			if pending < 0 {
				pending = i
			}
			continue
		}
		if pending >= 0 && len(out) > 0 {
			out, offsets = append(out, ' '), append(offsets, pending)
		}
		pending = -1
		size := utf8.RuneLen(r)
		if r == utf8.RuneError {
			_, size = utf8.DecodeRuneInString(value[i:])
		}
		for j := range size {
			out, offsets = append(out, value[i+j]), append(offsets, i+j)
		}
	}
	return string(out), offsets
}

// ReconcileHandoffInput states that a handoff still holds for a newer plan.
type ReconcileHandoffInput struct {
	TaskID       string
	Key          string
	PlanRevision int
	Summary      string
	AuthorName   string
	Provenance   DocumentWriteProvenance
}

// ReconcileHandoff records the reconciliation and appends the reason to the
// handoff, so its reader sees what changed in the plan.
func (s *DocumentService) ReconcileHandoff(ctx context.Context, in ReconcileHandoffInput) (*models.TaskDocument, error) {
	repo, err := s.contracts()
	if err != nil {
		return nil, err
	}
	if in.Summary = strings.TrimSpace(in.Summary); in.Summary == "" {
		return nil, fmt.Errorf("%w: summary is required", ErrHandoffReconciliationInvalid)
	}
	head, err := s.GetDocument(ctx, in.TaskID, in.Key)
	if err != nil {
		return nil, err
	}
	if head.Type != models.DocumentTypeHandoff {
		return nil, fmt.Errorf("%w: %s is not a handoff", ErrHandoffReconciliationInvalid, in.Key)
	}
	if head.SupersededBy != "" {
		return nil, fmt.Errorf("%w: superseded by %s", ErrHandoffReconciliationInvalid, head.SupersededBy)
	}
	head.Content = fmt.Sprintf("%s\n\n---\n\n**Reconciled with plan revision %d:** %s\n",
		strings.TrimRight(head.Content, "\n"), in.PlanRevision, in.Summary)
	rev := &models.TaskDocumentRevision{
		TaskID: in.TaskID, DocumentKey: in.Key, Title: head.Title, Content: head.Content,
		AuthorKind: createdByAgent, AuthorName: in.AuthorName,
		SourceTaskID:         provenancePtr(in.Provenance.SourceTaskID),
		SourceSessionID:      provenancePtr(in.Provenance.SourceSessionID),
		SourceWorkflowStepID: provenancePtr(in.Provenance.SourceWorkflowStepID),
	}
	if err := repo.ReconcileHandoff(ctx, head, rev, in.PlanRevision); err != nil {
		return nil, err
	}
	s.publishDocumentChanged(ctx, in.TaskID, in.Key)
	return s.GetDocument(ctx, in.TaskID, in.Key)
}

var documentKeyToken = regexp.MustCompile(`[\pL\pN][\pL\pN._-]*`)

// checkHandoffReferences refuses text that sends an agent to a handoff written
// for an older plan. When it names several, the newest one counts, because the
// others are history. Text that names no handoff always passes.
func checkHandoffReferences(ctx context.Context, store any, taskID, text string) error {
	repo, ok := store.(repository.TaskContractRepository)
	if !ok || strings.TrimSpace(text) == "" {
		return nil
	}
	stamps, planRevision, err := repo.ListHandoffStamps(ctx, taskID)
	if err != nil {
		return fmt.Errorf("check handoff: %w", err)
	}
	if len(stamps) == 0 || planRevision == 0 {
		return nil
	}
	named := make(map[string]bool)
	for _, token := range documentKeyToken.FindAllString(text, -1) {
		named[strings.TrimRight(token, "._-")] = true
	}
	for i := range stamps {
		if !named[stamps[i].Key] {
			continue
		}
		if !stamps[i].StaleFor(planRevision) {
			return nil
		}
		return &workflowmove.HandoffStaleError{
			Key: stamps[i].Key, HandoffRevision: stamps[i].EffectivePlanRevision(), PlanRevision: planRevision,
		}
	}
	return nil
}

// CheckHandoffReferences applies the stale-handoff rule to text that is about
// to start or advance work on a task.
func (s *Service) CheckHandoffReferences(ctx context.Context, taskID, text string) error {
	return checkHandoffReferences(ctx, s.tasks, taskID, text)
}

// WithoutSuperseded drops handoffs that a newer one replaced.
func WithoutSuperseded(docs []*models.TaskDocument) []*models.TaskDocument {
	out := make([]*models.TaskDocument, 0, len(docs))
	for _, doc := range docs {
		if doc != nil && doc.SupersededBy == "" {
			out = append(out, doc)
		}
	}
	return out
}
