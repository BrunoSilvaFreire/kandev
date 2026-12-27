// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: review verdicts, the two-round limit and issues that agents file for
// out-of-plan findings.
// Connections: called from review.go, config_task_handlers.go and handlers.go;
// rules in task/service/evidence_rules.go; GitHub through AgentIssueOpener.
// Caveats: the round question has no waiting tool call. The user's answer
// arrives as a new turn, so the agent must end its turn first.

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/kandev/kandev/internal/clarification"
	"github.com/kandev/kandev/internal/clarification/protocol"
	"github.com/kandev/kandev/internal/task/models"
	"github.com/kandev/kandev/internal/task/service"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// AgentIssueOpener opens a GitHub issue as the workspace's automation identity.
type AgentIssueOpener interface {
	OpenAgentIssue(ctx context.Context, workspaceID, owner, repo, title, body string, labels []string) (string, error)
}

const agentFiledLabel = "agent-filed"

// SetAgentIssueOpener enables file_review_finding_issue_kandev. Without it the
// tool explains that the user has not turned it on.
func (h *Handlers) SetAgentIssueOpener(opener AgentIssueOpener) { h.agentIssueOpener = opener }

func reviewRoundQuestion() clarification.Question {
	return clarification.Question{
		ID: "review_round", Title: "Review", Prompt: "Two reviews in a row asked for changes on this plan. How should this task go on?",
		Options: []protocol.Option{
			{ID: "continue", Label: "Continue", Description: "Fix the open findings and review again."},
			{ID: "narrow", Label: "Narrow the scope", Description: "Change the plan so it covers less, then go on."},
			{ID: "follow_ups", Label: "Accept with follow-ups", Description: "Accept the work as it is and track the open findings separately."},
			{ID: "stop", Label: "Stop", Description: "Stop work on this task."},
		},
	}
}

// raiseReviewRoundQuestion asks the user once when the limit is reached. It
// returns the question's ID, or "" when no question is due.
func (h *Handlers) raiseReviewRoundQuestion(ctx context.Context, run *models.TaskReviewRun) (string, error) {
	due, err := h.reviewService.RoundLimitReached(ctx, run.TaskID)
	if err != nil || !due {
		return "", err
	}
	if h.messageCreator == nil || run.SessionID == "" {
		return "", errors.New("no session to ask the user in")
	}
	pendingID := uuid.NewString()
	if _, err := h.messageCreator.CreateClarificationRequestMessages(ctx, run.TaskID, run.SessionID, pendingID,
		[]clarification.Question{reviewRoundQuestion()}, "", nil); err != nil {
		return "", err
	}
	return pendingID, h.reviewService.LinkRoundQuestion(ctx, run, pendingID)
}

// reviewRoundPending refuses a new round while the user has not answered.
func (h *Handlers) reviewRoundPending(ctx context.Context, taskID string) error {
	if h.reviewService == nil || h.sessionRepo == nil {
		return nil
	}
	pendingID, err := h.reviewService.LatestRoundQuestion(ctx, taskID)
	if err != nil || pendingID == "" {
		return err
	}
	reader, ok := h.sessionRepo.(clarificationDurableReader)
	if !ok {
		return nil
	}
	messages, err := reader.FindMessagesByPendingID(ctx, pendingID)
	if err != nil || len(messages) == 0 {
		return err
	}
	if _, _, answered := clarification.RecordedOutcome(pendingID, messages, h.logger); answered {
		return nil
	}
	return fmt.Errorf("review_round_limit: two reviews asked for changes; question %s waits for the user. End your turn; the answer starts a new one", pendingID)
}

type fileFindingIssueRequest struct {
	TaskID    string `json:"task_id"`
	SessionID string `json:"session_id"`
	FindingID string `json:"finding_id"`
	Reason    string `json:"reason"`
}

// handleFileReviewFindingIssue records first and calls GitHub second, so no
// issue can exist without an audit row.
func (h *Handlers) handleFileReviewFindingIssue(ctx context.Context, msg *ws.Message) (*ws.Message, error) {
	var req fileFindingIssueRequest
	if err := json.Unmarshal(msg.Payload, &req); err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeBadRequest, "Invalid payload: "+err.Error(), nil)
	}
	refuse := func(text string) (*ws.Message, error) {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeValidation, text, nil)
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if req.TaskID == "" || req.FindingID == "" || req.Reason == "" {
		return refuse("task_id, finding_id and reason are required")
	}
	task, err := h.taskSvc.GetTask(ctx, req.TaskID)
	if err != nil {
		return h.handleCompletionGateOpError(msg, err)
	}
	finding, err := h.findingOfTask(ctx, req.TaskID, req.FindingID)
	if err != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "Failed to load task review", nil)
	}
	switch {
	case finding == nil:
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeNotFound, "Review finding not found", nil)
	case finding.PlanScope != models.ReviewScopeOutOfPlan:
		return refuse("finding_in_plan: this finding belongs to the plan; fix it in this task")
	case needsUser(finding):
		return refuse("finding_needs_user: security, data-loss and production-safety findings go to the user; ask with ask_user_question_kandev")
	case h.agentIssueOpener == nil:
		return refuse("agent_issues_disabled: the user has not turned on agent-filed issues; list the finding in your summary instead")
	}
	owner, name, err := h.gitHubRepositoryOf(ctx, task, finding)
	if err != nil {
		return refuse(err.Error())
	}
	store, ok := h.taskRepo.(agentIssueStore)
	if !ok {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "agent issue records are unavailable", nil)
	}
	sessionID, agent := resolvedConductActor(ctx, req.SessionID)
	record := &models.AgentFiledIssue{TaskID: task.ID, SessionID: sessionID, FindingID: finding.ID,
		Agent: agent, Reason: req.Reason, Repository: owner + "/" + name}
	existing, err := store.RecordAgentFiledIssue(ctx, record)
	if err != nil {
		h.logger.Error("agent-filed issue not recorded; not opened", zap.String("task_id", task.ID), zap.Error(err))
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "the audit record could not be written, so no issue was opened", nil)
	}
	if existing != nil {
		return ws.NewResponse(msg.ID, msg.Action, map[string]any{"issue": existing, "already_filed": true, "thread_post": issueThreadPost(existing)})
	}
	url, openErr := h.agentIssueOpener.OpenAgentIssue(ctx, task.WorkspaceID, owner, name, finding.Title,
		agentIssueBody(record, finding), []string{agentFiledLabel})
	record.State, record.IssueURL = models.AgentIssueOpened, url
	if openErr != nil {
		record.State = models.AgentIssueFailed
	}
	if err := store.FinishAgentFiledIssue(context.WithoutCancel(ctx), record.ID, record.State, url); err != nil {
		h.logger.Error("agent-filed issue outcome not stored", zap.String("record_id", record.ID), zap.String("url", url), zap.Error(err))
	}
	if openErr != nil {
		return ws.NewError(msg.ID, msg.Action, ws.ErrorCodeInternalError, "GitHub did not open the issue: "+openErr.Error(), nil)
	}
	return ws.NewResponse(msg.ID, msg.Action, map[string]any{"issue": record, "thread_post": issueThreadPost(record)})
}

// issueThreadPost is the text the agent posts in its task's room thread. Kandev
// does not know the rooms, so the agent has to post it.
func issueThreadPost(issue *models.AgentFiledIssue) string {
	if issue.IssueURL == "" {
		return ""
	}
	return fmt.Sprintf("Filed an out-of-plan finding as an issue: %s", issue.IssueURL)
}

type agentIssueStore interface {
	RecordAgentFiledIssue(ctx context.Context, issue *models.AgentFiledIssue) (*models.AgentFiledIssue, error)
	FinishAgentFiledIssue(ctx context.Context, id, state, issueURL string) error
}

func (h *Handlers) findingOfTask(ctx context.Context, taskID, findingID string) (*models.TaskReviewFinding, error) {
	taskReview, err := h.reviewService.GetTaskReview(ctx, taskID)
	if err != nil {
		return nil, err
	}
	for _, finding := range taskReview.Findings {
		if finding != nil && finding.ID == findingID {
			return finding, nil
		}
	}
	return nil, nil
}

// userOnlyTopics mark findings that must reach the user and never a tracker.
var userOnlyTopics = []string{
	"security", "secret", "credential", "password", "vulnerab", "injection", "auth bypass", "privilege",
	"data loss", "data corruption", "production", "outage",
}

// needsUser errs towards the user: a blocker, or any mention of a topic above.
func needsUser(finding *models.TaskReviewFinding) bool {
	if finding.Severity == models.ReviewSeverityBlocker {
		return true
	}
	text := strings.ToLower(finding.Category + " " + finding.Title + " " + finding.Body)
	text = strings.NewReplacer("-", " ", "_", " ").Replace(text)
	for _, topic := range userOnlyTopics {
		if strings.Contains(text, topic) {
			return true
		}
	}
	return false
}

func (h *Handlers) gitHubRepositoryOf(ctx context.Context, task *models.Task, finding *models.TaskReviewFinding) (owner, name string, err error) {
	repos, ok := h.taskRepo.(interface {
		GetRepository(ctx context.Context, id string) (*models.Repository, error)
	})
	if !ok {
		return "", "", errors.New("repository_unknown: repositories are unavailable")
	}
	for _, linked := range task.Repositories {
		repository, getErr := repos.GetRepository(ctx, linked.RepositoryID)
		if getErr != nil || repository == nil {
			continue
		}
		matches := repository.ID == finding.RepositoryID ||
			(finding.RepositoryName != "" && (finding.RepositoryName == repository.Name || finding.RepositoryName == repository.ProviderName)) ||
			(finding.RepositoryID == "" && finding.RepositoryName == "" && len(task.Repositories) == 1)
		if matches && repository.Provider == "github" && repository.ProviderOwner != "" && repository.ProviderName != "" {
			return repository.ProviderOwner, repository.ProviderName, nil
		}
	}
	return "", "", errors.New("repository_unknown: the finding does not name a GitHub repository of this task")
}

func agentIssueBody(record *models.AgentFiledIssue, finding *models.TaskReviewFinding) string {
	return fmt.Sprintf("%s\n\n`%s:%d` · severity %s\n\n**Why this is filed:** %s\n\n---\nFiled by an agent. Kandev task `%s`, session `%s`, finding `%s`.\n",
		finding.Body, finding.FilePath, finding.StartLine, finding.Severity, record.Reason, record.TaskID, record.SessionID, record.FindingID)
}

// refusedVerdict maps the verdict rules onto a tool error, or returns nil.
func (h *Handlers) refusedVerdict(ctx context.Context, taskID, sessionID string, verdict models.ReviewVerdict) error {
	if verdict == "" {
		return nil
	}
	if err := h.reviewRoundPending(ctx, taskID); err != nil {
		return err
	}
	if verdict != models.ReviewVerdictPass || h.taskSvc == nil {
		return nil
	}
	return h.taskSvc.CheckIndependentVerification(ctx, taskID, sessionID)
}

// evidenceRefusal turns an evidence rule error into the caller's answer. A
// claimed run that did not happen is the one breach among them.
func (h *Handlers) evidenceRefusal(ctx context.Context, msg *ws.Message, taskID, sessionID string, err error) (*ws.Message, error) {
	var notObserved *models.EvidenceCommandNotObservedError
	if errors.As(err, &notObserved) {
		kind := models.ConductKindEvidenceClaimedNotRun
		if notObserved.Unrecorded {
			kind = models.ConductKindEvidenceCommandNotObserved
		}
		h.recordConduct(ctx, taskID, sessionID, models.ConductRuleEvidence, kind, err.Error())
	}
	return h.handleCompletionGateOpError(msg, err)
}

func isEvidenceRuleError(err error) bool {
	var level *models.EvidenceLevelInsufficientError
	var notObserved *models.EvidenceCommandNotObservedError
	return errors.As(err, &level) || errors.As(err, &notObserved) || errors.Is(err, service.ErrWaiverNotFromUser)
}
