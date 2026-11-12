package orchestrator

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/kandev/kandev/internal/task/models"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
)

// Extraction-input bounds. The attached transcript keeps its newest content and
// is tail-truncated; discovery items are added until the whole discovery block
// reaches its cap. Every handoff is therefore bounded by
// source transcript + 3 * attachedTranscriptionLimit + discoveryLimit.
const (
	handoffAttachedTranscriptLimit = 24000
	handoffDiscoveryLimit          = 32000
	handoffDiscoveryMessageTail    = 2000
)

// Fixed extraction-input headings. The extractor's output sections are named
// after them so provenance is visible in both directions.
const (
	handoffSourceConversationHeading = "## Source conversation"
	handoffAttachedByUserHeading     = "## Attached by user"
	handoffDiscoveryMaterialHeading  = "## Discovery material"
	handoffUserInstructionsHeading   = "## User instructions for extraction"
)

// HandoffRequest are the user's choices for one handoff. It is shared by the
// resume endpoint, the draft endpoint, the MCP resume tool, and (mirrored by
// move.HandoffOptions) move entry options.
type HandoffRequest struct {
	Instructions       string   `json:"instructions,omitempty"`
	AttachedSessionIDs []string `json:"attached_session_ids,omitempty"`
	Discovery          string   `json:"discovery,omitempty"`
}

// HandoffAttachment names one session attached to a handoff, for provenance.
type HandoffAttachment struct {
	SessionID string `json:"session_id"`
	Label     string `json:"label"`
}

// HandoffDocumentRef is one task document surfaced to the extractor during
// discovery.
type HandoffDocumentRef struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

// HandoffRelatedTaskDiscovery is one related task's discovery material.
type HandoffRelatedTaskDiscovery struct {
	ID        string               `json:"id"`
	Title     string               `json:"title"`
	State     string               `json:"state"`
	Documents []HandoffDocumentRef `json:"documents,omitempty"`
}

// HandoffDiscoveryProvider supplies the bounded, server-selected discovery
// corpus. It is optional: when nil, discovery still lists the task's own
// sessions and their last agent message, but task and related-task documents
// are omitted.
type HandoffDiscoveryProvider interface {
	TaskDocuments(ctx context.Context, taskID string) ([]HandoffDocumentRef, error)
	RelatedTasks(ctx context.Context, callerTaskID, taskID string) ([]HandoffRelatedTaskDiscovery, error)
}

// SetHandoffDiscoveryProvider wires the discovery corpus source used by
// task/related handoff discovery scopes.
func (s *Service) SetHandoffDiscoveryProvider(provider HandoffDiscoveryProvider) {
	s.handoffDiscovery = provider
}

// normalize trims the instructions, normalizes the discovery scope, and trims
// each attached session id. Duplicates are preserved so validation rejects
// them rather than silently collapsing user input.
func (r HandoffRequest) normalize() HandoffRequest {
	normalized := HandoffRequest{
		Instructions: strings.TrimSpace(r.Instructions),
		Discovery:    workflowmove.NormalizeHandoffDiscovery(r.Discovery),
	}
	if len(r.AttachedSessionIDs) > 0 {
		normalized.AttachedSessionIDs = make([]string, 0, len(r.AttachedSessionIDs))
		for _, id := range r.AttachedSessionIDs {
			normalized.AttachedSessionIDs = append(normalized.AttachedSessionIDs, strings.TrimSpace(id))
		}
	}
	return normalized
}

func (r HandoffRequest) isEmpty() bool {
	normalized := r.normalize()
	return normalized.Instructions == "" &&
		len(normalized.AttachedSessionIDs) == 0 &&
		normalized.Discovery == workflowmove.HandoffDiscoveryNone
}

// validateHandoffRequest applies the shared handoff rules plus the task-scope
// rule: every attached session must belong to the source session's task.
func (s *Service) validateHandoffRequest(ctx context.Context, source *models.TaskSession, req HandoffRequest) error {
	if source == nil {
		return workflowmove.HandoffRequestError{Reason: workflowmove.HandoffInvalidAttachmentNotFound}
	}
	normalized := req.normalize()
	if err := workflowmove.ValidateHandoffRequestShape(
		normalized.Discovery, normalized.AttachedSessionIDs, source.ID,
	); err != nil {
		return err
	}
	for _, id := range normalized.AttachedSessionIDs {
		attached, err := s.repo.GetTaskSession(ctx, id)
		if err != nil || attached == nil {
			return workflowmove.HandoffRequestError{Reason: workflowmove.HandoffInvalidAttachmentNotFound}
		}
		if attached.TaskID != source.TaskID {
			return workflowmove.HandoffRequestError{Reason: workflowmove.HandoffInvalidAttachmentOtherTask}
		}
	}
	return nil
}

// handoffAttachmentLabels returns the deterministic attached-session list for
// the response, in request order.
func (s *Service) handoffAttachmentLabels(ctx context.Context, source *models.TaskSession, req HandoffRequest) []HandoffAttachment {
	normalized := req.normalize()
	if len(normalized.AttachedSessionIDs) == 0 {
		return nil
	}
	attachments := make([]HandoffAttachment, 0, len(normalized.AttachedSessionIDs))
	ordinals := s.handoffSessionOrdinals(ctx, source.TaskID)
	for _, id := range normalized.AttachedSessionIDs {
		label := "Session"
		if session, err := s.repo.GetTaskSession(ctx, id); err == nil && session != nil {
			label = handoffSessionLabel(session, ordinals[session.ID])
		}
		attachments = append(attachments, HandoffAttachment{SessionID: id, Label: label})
	}
	return attachments
}

// buildHandoffExtractionInput renders the single {{ConversationHistory}} string
// the extractor sees. An empty request reproduces the plain source transcript
// under the fixed "## Source conversation" heading.
func (s *Service) buildHandoffExtractionInput(
	ctx context.Context, source *models.TaskSession, req HandoffRequest,
) (string, error) {
	if source == nil {
		return "", ErrResumeHandoffEmpty
	}
	sourceMessages, err := s.repo.ListMessages(ctx, source.ID)
	if err != nil {
		return "", fmt.Errorf("failed to list session messages: %w", err)
	}
	transcript := formatHandoffTranscript(sourceMessages)
	if strings.TrimSpace(transcript) == "" {
		return "", ErrResumeHandoffEmpty
	}
	normalized := req.normalize()

	var builder strings.Builder
	builder.WriteString(handoffSourceConversationHeading)
	builder.WriteString("\n")
	builder.WriteString(transcript)
	if normalized.Instructions != "" {
		builder.WriteString("\n\n")
		builder.WriteString(handoffUserInstructionsHeading)
		builder.WriteString("\n")
		builder.WriteString(normalized.Instructions)
	}

	if attached := s.handoffAttachedSection(ctx, normalized.AttachedSessionIDs); attached != "" {
		builder.WriteString("\n\n")
		builder.WriteString(handoffAttachedByUserHeading)
		builder.WriteString("\n")
		builder.WriteString(attached)
	}
	if normalized.Discovery != workflowmove.HandoffDiscoveryNone {
		material := s.handoffDiscoveryMaterial(ctx, source, normalized)
		if material != "" {
			builder.WriteString("\n\n")
			builder.WriteString(handoffDiscoveryMaterialHeading)
			builder.WriteString("\n")
			builder.WriteString(material)
		}
	}
	return builder.String(), nil
}

// handoffAttachedSection renders one "### Session" block per attached session,
// each tail-truncated so the newest content survives.
func (s *Service) handoffAttachedSection(ctx context.Context, attachedSessionIDs []string) string {
	if len(attachedSessionIDs) == 0 {
		return ""
	}
	ordinals := map[string]int{}
	if session, err := s.repo.GetTaskSession(ctx, attachedSessionIDs[0]); err == nil && session != nil {
		ordinals = s.handoffSessionOrdinals(ctx, session.TaskID)
	}
	blocks := make([]string, 0, len(attachedSessionIDs))
	for _, id := range attachedSessionIDs {
		session, err := s.repo.GetTaskSession(ctx, id)
		if err != nil || session == nil {
			continue
		}
		messages, msgErr := s.repo.ListMessages(ctx, id)
		if msgErr != nil {
			continue
		}
		ordinal := ordinals[session.ID]
		blocks = append(blocks, fmt.Sprintf("### %s\n%s",
			handoffSessionLabel(session, ordinal),
			tailTruncate(formatHandoffTranscript(messages), handoffAttachedTranscriptLimit)))
	}
	return strings.Join(blocks, "\n\n")
}

// handoffDiscoveryMaterial renders the discovery corpus in the fixed order
// (task sessions, task documents, related tasks) until the block cap is
// reached.
func (s *Service) handoffDiscoveryMaterial(
	ctx context.Context, source *models.TaskSession, req HandoffRequest,
) string {
	blocks := make([]string, 0, 8)
	blocks = append(blocks, s.handoffDiscoverySessions(ctx, source, req.AttachedSessionIDs)...)
	if s.handoffDiscovery != nil {
		if docs, err := s.handoffDiscovery.TaskDocuments(ctx, source.TaskID); err == nil {
			if block := formatDiscoveryDocuments("Task documents", docs); block != "" {
				blocks = append(blocks, block)
			}
		}
		if req.Discovery == workflowmove.HandoffDiscoveryRelated {
			if related, err := s.handoffDiscovery.RelatedTasks(ctx, source.TaskID, source.TaskID); err == nil {
				for _, task := range related {
					if task.ID == "" || task.ID == source.TaskID {
						continue
					}
					blocks = append(blocks, formatDiscoveryRelatedTask(task))
				}
			}
		}
	}
	return capHandoffBlocks(blocks, handoffDiscoveryLimit)
}

// handoffDiscoverySessions lists every non-attached sibling session of the
// source's task with its last agent message.
func (s *Service) handoffDiscoverySessions(
	ctx context.Context, source *models.TaskSession, attachedSessionIDs []string,
) []string {
	sessions, err := s.repo.ListTaskSessions(ctx, source.TaskID)
	if err != nil {
		return nil
	}
	skip := make(map[string]struct{}, len(attachedSessionIDs)+1)
	skip[source.ID] = struct{}{}
	for _, id := range attachedSessionIDs {
		skip[id] = struct{}{}
	}
	blocks := make([]string, 0, len(sessions))
	ordinals := make(map[string]int, len(sessions))
	ordered := append([]*models.TaskSession(nil), sessions...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].StartedAt.Equal(ordered[j].StartedAt) {
			return ordered[i].ID < ordered[j].ID
		}
		return ordered[i].StartedAt.Before(ordered[j].StartedAt)
	})
	for i, session := range ordered {
		if session != nil {
			ordinals[session.ID] = i + 1
		}
	}
	for _, session := range sessions {
		if session == nil {
			continue
		}
		if _, excluded := skip[session.ID]; excluded {
			continue
		}
		lines := fmt.Sprintf("- %s [%s]", handoffSessionLabel(session, ordinals[session.ID]), session.State)
		if tail := s.lastAgentMessageTail(ctx, session.ID); tail != "" {
			lines += ": " + tail
		}
		blocks = append(blocks, lines)
	}
	if len(blocks) == 0 {
		return nil
	}
	return []string{"Task sessions\n" + strings.Join(blocks, "\n")}
}

// lastAgentMessageTail returns the newest agent-authored message content,
// tail-truncated to handoffDiscoveryMessageTail.
func (s *Service) lastAgentMessageTail(ctx context.Context, sessionID string) string {
	messages, err := s.repo.ListMessages(ctx, sessionID)
	if err != nil {
		return ""
	}
	for i := len(messages) - 1; i >= 0; i-- {
		message := messages[i]
		if message == nil || message.AuthorType != models.MessageAuthorAgent {
			continue
		}
		if message.Type != "" && message.Type != models.MessageTypeMessage && message.Type != models.MessageTypeContent {
			continue
		}
		if strings.TrimSpace(message.Content) == "" {
			continue
		}
		return tailTruncate(message.Content, handoffDiscoveryMessageTail)
	}
	return ""
}

func (s *Service) handoffSessionOrdinals(ctx context.Context, taskID string) map[string]int {
	sessions, err := s.repo.ListTaskSessions(ctx, taskID)
	if err != nil {
		return nil
	}
	ordered := append([]*models.TaskSession(nil), sessions...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].StartedAt.Equal(ordered[j].StartedAt) {
			return ordered[i].ID < ordered[j].ID
		}
		return ordered[i].StartedAt.Before(ordered[j].StartedAt)
	})
	ordinals := make(map[string]int, len(ordered))
	for i, session := range ordered {
		if session != nil {
			ordinals[session.ID] = i + 1
		}
	}
	return ordinals
}

// handoffSessionLabel uses a user name, then the snapshot display name, then a readable ordinal.
func handoffSessionLabel(session *models.TaskSession, ordinal int) string {
	if session == nil {
		return "Session"
	}
	if name := strings.TrimSpace(session.Name); name != "" {
		return name
	}
	for _, key := range []string{"name", "label", "agent_display_name", "agent_name"} {
		if profile, ok := session.AgentProfileSnapshot[key].(string); ok && strings.TrimSpace(profile) != "" {
			if ordinal > 0 {
				return fmt.Sprintf("Session %d · %s", ordinal, strings.TrimSpace(profile))
			}
			return "Session · " + strings.TrimSpace(profile)
		}
	}
	if ordinal > 0 {
		return fmt.Sprintf("Session %d", ordinal)
	}
	return "Session"
}

func formatDiscoveryDocuments(heading string, docs []HandoffDocumentRef) string {
	if len(docs) == 0 {
		return ""
	}
	lines := make([]string, 0, len(docs))
	for _, doc := range docs {
		lines = append(lines, fmt.Sprintf("- %s: %s", doc.Key, doc.Title))
	}
	return heading + "\n" + strings.Join(lines, "\n")
}

func formatDiscoveryRelatedTask(task HandoffRelatedTaskDiscovery) string {
	block := fmt.Sprintf("Related task %q (%s) [%s]", task.Title, task.ID, task.State)
	if docs := formatDiscoveryDocuments("Documents", task.Documents); docs != "" {
		block += "\n" + docs
	}
	return block
}

// capHandoffBlocks joins blocks with blank lines until the cap would be
// exceeded, so discovery material is never unbounded.
func capHandoffBlocks(blocks []string, limit int) string {
	var builder strings.Builder
	for _, block := range blocks {
		if block == "" {
			continue
		}
		separator := ""
		if builder.Len() > 0 {
			separator = "\n\n"
		}
		if builder.Len()+len(separator)+len(block) > limit {
			break
		}
		builder.WriteString(separator)
		builder.WriteString(block)
	}
	return builder.String()
}

// tailTruncate keeps the newest limit characters, prefixing a marker naming how
// many characters were dropped. Truncation is on rune boundaries so a multi-byte
// UTF-8 character is never split into invalid bytes.
func tailTruncate(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	dropped := len(runes) - limit
	return fmt.Sprintf("[...%d earlier characters truncated...]\n", dropped) + string(runes[len(runes)-limit:])
}
