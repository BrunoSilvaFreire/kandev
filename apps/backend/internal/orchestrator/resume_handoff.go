// @doc-scout 2026-12-23 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: extract a summary of a session, reset its context and send the summary
// back as the first prompt (resume with handoff), or return it as a draft.
// Caveats: a reset cannot be undone, so recovery blocks are checked before it.
// See recovery_precheck.go.

package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/kandev/kandev/internal/task/models"
	workflowmove "github.com/kandev/kandev/internal/workflow/move"
	"go.uber.org/zap"
)

const (
	// ResumeHandoffAgentID is the builtin utility agent for extracting factual resume handoffs.
	ResumeHandoffAgentID = "builtin-extract-resume-handoff"
)

var (
	// ErrResumeHandoffEmpty is returned when resume handoff extraction produces no text.
	ErrResumeHandoffEmpty = errors.New("resume handoff extraction produced no text")

	// ErrSessionNotEligible is returned when a session is not in WAITING_FOR_INPUT state or has no live agent execution.
	ErrSessionNotEligible = errors.New("session not eligible for resume with handoff")

	// ErrExtractionFailed is returned when the sessionless utility prompt execution fails.
	ErrExtractionFailed = errors.New("failed to extract resume handoff")

	// ErrContextResetFailed is returned when resetting the live agent context fails.
	ErrContextResetFailed = errors.New("failed to reset agent context")

	// ErrProviderUnavailable is returned when the session's provider quota is exhausted.
	ErrProviderUnavailable = errors.New("provider quota exhausted")

	// ErrInvalidHandoffRequest classifies every rejected handoff request shape,
	// shared with the move entry options contract.
	ErrInvalidHandoffRequest = workflowmove.ErrInvalidHandoffRequest
)

// ResumeHandoffResult is the outcome of a ResumeWithHandoff operation.
type ResumeHandoffResult struct {
	Handoff string `json:"handoff"`
	Prompt  string `json:"prompt"`
	Sent    bool   `json:"sent"`
	// Attached is the deterministic provenance list: one entry per session the
	// user attached, in request order.
	Attached []HandoffAttachment `json:"attached,omitempty"`
}

// HandoffDraftResult is the outcome of a DraftHandoff operation: the extracted
// summary and the composed prompt, with no reset, message, or send.
type HandoffDraftResult struct {
	Handoff  string              `json:"handoff"`
	Prompt   string              `json:"prompt"`
	Attached []HandoffAttachment `json:"attached,omitempty"`
}

// formatHandoffTranscript converts a sequence of task session messages into a
// transcript string for the extraction utility model, matching the web client format.
func formatHandoffTranscript(messages []*models.Message) string {
	var parts []string
	for _, m := range messages {
		if m == nil {
			continue
		}
		if m.Type == "" || m.Type == models.MessageTypeMessage || m.Type == models.MessageTypeContent {
			role := "Agent"
			if m.AuthorType == models.MessageAuthorUser {
				role = "User"
			}
			parts = append(parts, fmt.Sprintf("%s: %s", role, m.Content))
		}
	}
	return strings.Join(parts, "\n\n")
}

// composeResumeHandoffPrompt formats the final prompt sent to the fresh session context.
// When instructions is non-empty, it appends an "## Additional instructions" section per D3.
func composeResumeHandoffPrompt(handoff, instructions string) string {
	trimmedInstructions := strings.TrimSpace(instructions)
	if trimmedInstructions == "" {
		return handoff
	}
	return fmt.Sprintf("%s\n\n## Additional instructions\n\n%s", handoff, trimmedInstructions)
}

// extractResumeHandoff builds the bounded extraction input for a session and
// invokes the builtin extract-resume-handoff utility agent. An empty request
// reproduces the plain source transcript; the automatic continuation paths pass
// an empty request. The returned size is the extraction input length in
// characters, so every caller can log it without rebuilding the input.
func (s *Service) extractResumeHandoff(ctx context.Context, sessionID string, req HandoffRequest) (string, int, error) {
	if s.sessionlessRunner == nil {
		return "", 0, errors.New("sessionless utility runner not configured")
	}
	session, err := s.repo.GetTaskSession(ctx, sessionID)
	if err != nil {
		return "", 0, fmt.Errorf("failed to load session: %w", err)
	}
	if session == nil {
		return "", 0, ErrResumeHandoffEmpty
	}
	input, err := s.buildHandoffExtractionInput(ctx, session, req)
	if err != nil {
		return "", 0, err
	}
	inputChars := utf8.RuneCountInString(input)
	text, err := s.sessionlessRunner(ctx, ResumeHandoffAgentID, input)
	if err != nil {
		return "", inputChars, fmt.Errorf("%w: %v", ErrExtractionFailed, err)
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", inputChars, ErrResumeHandoffEmpty
	}
	return trimmed, inputChars, nil
}

func (s *Service) validateResumeHandoffEligibility(ctx context.Context, session *models.TaskSession) error {
	if session.State != models.TaskSessionStateWaitingForInput || session.IsPassthrough {
		return ErrSessionNotEligible
	}
	hasRunning, hasErr := s.repo.HasExecutorRunningRow(ctx, session.ID)
	if hasErr != nil || !hasRunning {
		return ErrSessionNotEligible
	}

	if s.profileExecutionResolver != nil {
		targetProfileID := session.ExecutionProfileID
		if targetProfileID == "" {
			targetProfileID = session.AgentProfileID
		}
		if targetProfileID != "" && s.profileExecutionResolver.ProfileQuotaExhausted(ctx, targetProfileID) {
			return ErrProviderUnavailable
		}
	}
	return nil
}

// ResumeWithHandoff extracts a facts-only handoff from the session transcript,
// resets the live agent's context, and dispatches the composed handoff and
// optional additional instructions as the first prompt of the fresh context.
func (s *Service) ResumeWithHandoff(ctx context.Context, sessionID string, req HandoffRequest) (ResumeHandoffResult, error) {
	if err := s.authorizeSession(ctx, sessionID); err != nil {
		return ResumeHandoffResult{}, err
	}

	session, err := s.repo.GetTaskSession(ctx, sessionID)
	if err != nil {
		return ResumeHandoffResult{}, fmt.Errorf("session not found: %w", err)
	}

	if err := s.validateResumeHandoffEligibility(ctx, session); err != nil {
		return ResumeHandoffResult{}, err
	}

	if err := s.requireNoOpenRecoveryBlock(ctx, sessionID); err != nil {
		return ResumeHandoffResult{}, err
	}

	if err := s.validateHandoffRequest(ctx, session, req); err != nil {
		return ResumeHandoffResult{}, err
	}

	handoff, inputChars, err := s.extractResumeHandoff(ctx, sessionID, req)
	if err != nil {
		s.logHandoffFailure("resume", sessionID, req, inputChars, err)
		return ResumeHandoffResult{}, ErrExtractionFailed
	}
	s.logHandoffSuccess("resume", sessionID, req, inputChars)

	// Extraction can take minutes, so a block may have opened meanwhile.
	if err := s.requireNoOpenRecoveryBlock(ctx, sessionID); err != nil {
		return ResumeHandoffResult{}, err
	}

	if err := s.ResetAgentContext(ctx, sessionID); err != nil {
		return ResumeHandoffResult{}, fmt.Errorf("%w: %w", ErrContextResetFailed, err)
	}

	composedPrompt := s.withTaskContract(ctx, session.TaskID, composeResumeHandoffPrompt(handoff, req.normalize().Instructions))

	// Record the user message before dispatch so it lands in the transcript at
	// the prompt boundary rather than after the agent's first reply events.
	if s.messageCreator != nil {
		meta := NewUserMessageMeta().WithPlanMode(false)
		if msgErr := s.messageCreator.CreateUserMessage(ctx, session.TaskID, composedPrompt, sessionID, s.getActiveTurnID(sessionID), meta.ToMap()); msgErr != nil {
			s.logger.Error("resume with handoff: failed to create user message",
				zap.String("session_id", sessionID),
				zap.Error(msgErr))
		}
	}

	attached := s.handoffAttachmentLabels(ctx, session, req)
	_, promptErr := s.PromptTask(ctx, session.TaskID, sessionID, composedPrompt, "", false, nil, true)
	if promptErr != nil {
		s.logger.Warn("resume with handoff: failed to dispatch prompt to agent after reset",
			zap.String("session_id", sessionID),
			zap.Error(promptErr))
		return ResumeHandoffResult{
			Handoff:  handoff,
			Prompt:   composedPrompt,
			Sent:     false,
			Attached: attached,
		}, nil
	}

	return ResumeHandoffResult{
		Handoff:  handoff,
		Prompt:   composedPrompt,
		Sent:     true,
		Attached: attached,
	}, nil
}

// DraftHandoff extracts a handoff and returns the composed prompt without
// resetting a context, creating a message, or prompting any session. It has no
// live-execution requirement, so it works for a session whose agent stopped.
func (s *Service) DraftHandoff(ctx context.Context, sessionID string, req HandoffRequest) (HandoffDraftResult, error) {
	if err := s.authorizeSession(ctx, sessionID); err != nil {
		return HandoffDraftResult{}, err
	}
	session, err := s.repo.GetTaskSession(ctx, sessionID)
	if err != nil {
		return HandoffDraftResult{}, fmt.Errorf("session not found: %w", err)
	}
	if session == nil {
		return HandoffDraftResult{}, fmt.Errorf("session not found")
	}
	if err := s.validateHandoffRequest(ctx, session, req); err != nil {
		return HandoffDraftResult{}, err
	}
	handoff, inputChars, err := s.extractResumeHandoff(ctx, sessionID, req)
	if err != nil {
		s.logHandoffFailure("draft", sessionID, req, inputChars, err)
		return HandoffDraftResult{}, ErrExtractionFailed
	}
	s.logHandoffSuccess("draft", sessionID, req, inputChars)
	return HandoffDraftResult{
		Handoff:  handoff,
		Prompt:   s.withTaskContract(ctx, session.TaskID, composeResumeHandoffPrompt(handoff, req.normalize().Instructions)),
		Attached: s.handoffAttachmentLabels(ctx, session, req),
	}, nil
}

// handoffLogFields are the shared, non-sensitive structured handoff fields: the
// normalized discovery scope, the attachment count, and the extraction input
// size in characters. Instruction text is never included.
func handoffLogFields(req HandoffRequest, inputChars int) []zap.Field {
	normalized := req.normalize()
	return []zap.Field{
		zap.String("discovery", normalized.Discovery),
		zap.Int("attached_count", len(normalized.AttachedSessionIDs)),
		zap.Int("input_chars", inputChars),
	}
}

// logHandoffSuccess emits the structured resume/draft success line. The input
// size comes from extractResumeHandoff, so it is never rebuilt here.
func (s *Service) logHandoffSuccess(path, sessionID string, req HandoffRequest, inputChars int) {
	fields := append([]zap.Field{
		zap.String("path", path),
		zap.String("session_id", sessionID),
	}, handoffLogFields(req, inputChars)...)
	s.logger.Info("session handoff", fields...)
}

// logHandoffFailure emits the structured resume/draft failure line. It carries
// the discovery scope, attachment count, and input size only — never
// instruction text.
func (s *Service) logHandoffFailure(path, sessionID string, req HandoffRequest, inputChars int, err error) {
	fields := append([]zap.Field{
		zap.String("path", path),
		zap.String("session_id", sessionID),
	}, handoffLogFields(req, inputChars)...)
	fields = append(fields, zap.Error(err))
	s.logger.Warn("session handoff: extraction failed", fields...)
}
