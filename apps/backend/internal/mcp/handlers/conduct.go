// @doc-scout owner="mcp/handlers" reviewed=2026-11-20 agent=opencode session=94a12bd2-2de6-4584-86a9-30ef72742190 issue=trustworthy-agent-operating-model
//
// Shared conduct-guardrail helpers. The refusal is always the answer the
// caller sees; recording it is a best-effort append that never changes the
// outcome, so a ledger write failure cannot turn a denial into a success.
package handlers

import (
	"context"
	"strings"

	"go.uber.org/zap"

	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/repository"
)

// conductRepo returns the append-only ledger when the wired task repository
// implements it.
func (h *Handlers) conductRepo() repository.ConductRepository {
	if h.taskRepo == nil {
		return nil
	}
	repo, _ := h.taskRepo.(repository.ConductRepository)
	return repo
}

// recordConduct appends one refusal or waiver record.
func (h *Handlers) recordConduct(
	ctx context.Context,
	taskID, sessionID string,
	rule models.ConductRule,
	kind models.ConductEventKind,
	detail string,
) {
	repo := h.conductRepo()
	if repo == nil || taskID == "" {
		return
	}
	actor := sessionID
	if actor == "" {
		actor = "mcp"
	}
	event := &models.ConductEvent{
		TaskID:    taskID,
		SessionID: sessionID,
		Rule:      rule,
		Kind:      kind,
		Actor:     actor,
		Detail:    detail,
	}
	if err := repo.AppendConductEvent(ctx, event); err != nil && h.logger != nil {
		h.logger.Warn("failed to record conduct event",
			zap.String("task_id", taskID),
			zap.String("kind", string(kind)),
			zap.Error(err))
	}
}

// conductReviewOpenItem is the health projection of one blocking finding.
type conductReviewOpenItem struct {
	FindingID string `json:"finding_id"`
	Severity  string `json:"severity"`
	Title     string `json:"title"`
	FilePath  string `json:"file_path,omitempty"`
	Category  string `json:"category,omitempty"`
	RunID     string `json:"run_id,omitempty"`
}

// blockingReviewItem reports whether a finding blocks completion. A blocker or
// major finding always blocks; a TODO category blocks regardless of severity.
func blockingReviewItem(finding *models.TaskReviewFinding) bool {
	if finding == nil || finding.Status != models.ReviewFindingOpen {
		return false
	}
	if finding.Severity == models.ReviewSeverityBlocker || finding.Severity == models.ReviewSeverityMajor {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(finding.Category), "todo")
}

// openBlockingReviewItems returns the current blocking findings for a task.
func (h *Handlers) openBlockingReviewItems(ctx context.Context, taskID string) []conductReviewOpenItem {
	if h.reviewService == nil || taskID == "" {
		return nil
	}
	review, err := h.reviewService.GetTaskReview(ctx, taskID)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("conduct gate: failed to read review findings",
				zap.String("task_id", taskID), zap.Error(err))
		}
		// Fail closed: an unreadable review cannot prove there is no blocker.
		return []conductReviewOpenItem{{
			FindingID: "review_unavailable",
			Severity:  string(models.ReviewSeverityBlocker),
			Title:     "task review findings could not be read",
		}}
	}
	items := make([]conductReviewOpenItem, 0, len(review.Findings))
	for _, finding := range review.Findings {
		if !blockingReviewItem(finding) {
			continue
		}
		items = append(items, conductReviewOpenItem{
			FindingID: finding.ID,
			Severity:  string(finding.Severity),
			Title:     finding.Title,
			FilePath:  finding.FilePath,
			Category:  finding.Category,
			RunID:     finding.RunID,
		})
	}
	return items
}

// conductEvents returns the newest bounded ledger entries for health.
func (h *Handlers) conductEvents(ctx context.Context, taskID string, limit int) []*models.ConductEvent {
	repo := h.conductRepo()
	if repo == nil || taskID == "" {
		return nil
	}
	events, err := repo.ListConductEvents(ctx, taskID, limit)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("task health: failed to read conduct events",
				zap.String("task_id", taskID), zap.Error(err))
		}
		return nil
	}
	return events
}
