// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: rules a completion evidence, a waiver or a pass verdict must meet
// before the gate accepts it.
// Connections: called by mcp/handlers/completion_gate.go and review.go; storage
// in repository/sqlite/evidence_rules.go.
// Caveats: agents reword commands, so a mismatch alone is only telemetry. Of 18
// honest evidences in the live history, 14 did not match word for word.

package service

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/kandev/kandev/internal/task/models"
)

type shellCommandReader interface {
	ListSessionShellCommands(ctx context.Context, sessionID string) ([]models.ShellCommandRecord, error)
	ListTaskShellCommands(ctx context.Context, taskID string) ([]models.ShellCommandRecord, error)
}

// EvidenceCheck is what CheckEvidence learned about an accepted evidence.
type EvidenceCheck struct {
	// CommandReworded is true when the task ran something like the cited
	// command, but not in those words.
	CommandReworded bool
}

// CheckEvidence applies the evidence level and command rules, in that order. An
// unknown criterion is left for the gate write to refuse.
func (s *Service) CheckEvidence(ctx context.Context, taskID, criterionID, sessionID string, evidence models.TaskCompletionEvidence) (EvidenceCheck, error) {
	gate, err := s.GetTaskCompletionGate(ctx, taskID)
	if err != nil {
		return EvidenceCheck{}, err
	}
	for _, criterion := range gate.Criteria {
		if criterion.ID == criterionID && !evidence.Level.Satisfies(criterion.RequiredLevel) {
			return EvidenceCheck{}, &models.EvidenceLevelInsufficientError{Required: criterion.RequiredLevel, Got: evidence.Level}
		}
	}
	reader, ok := s.tasks.(shellCommandReader)
	if !ok || (evidence.Command == "" && evidence.ToolCallID == "") {
		return EvidenceCheck{}, nil
	}
	own, err := reader.ListSessionShellCommands(ctx, sessionID)
	if err != nil {
		return EvidenceCheck{}, err
	}
	if evidence.ToolCallID != "" {
		return EvidenceCheck{}, checkCitedToolCall(own, evidence)
	}
	for _, record := range own {
		if record.Succeeded() && containsCommand(record.Command, evidence.Command) {
			return EvidenceCheck{}, nil
		}
	}
	all, err := reader.ListTaskShellCommands(ctx, taskID)
	if err != nil {
		return EvidenceCheck{}, err
	}
	if len(all) == 0 {
		return EvidenceCheck{}, &models.EvidenceCommandNotObservedError{
			Unrecorded: true, Problem: "this task has no recorded command; if your program does not report commands, cite an artifact instead",
		}
	}
	if !ranSomethingLike(all, evidence.Command) {
		return EvidenceCheck{}, &models.EvidenceCommandNotObservedError{Problem: "no command like it ran in this task"}
	}
	return EvidenceCheck{CommandReworded: true}, nil
}

func checkCitedToolCall(records []models.ShellCommandRecord, evidence models.TaskCompletionEvidence) error {
	refuse := func(problem string) error {
		return &models.EvidenceCommandNotObservedError{ToolCallID: evidence.ToolCallID, Problem: problem}
	}
	for _, record := range records {
		if record.ToolCallID != evidence.ToolCallID {
			continue
		}
		if !record.Succeeded() {
			return refuse("the cited tool call did not succeed")
		}
		if evidence.Command != "" && !containsCommand(record.Command, evidence.Command) &&
			!ranSomethingLike([]models.ShellCommandRecord{record}, evidence.Command) {
			return refuse("the cited tool call ran a different command")
		}
		return nil
	}
	return refuse("the cited tool call is not in this session")
}

func containsCommand(ran, cited string) bool {
	ran, _ = collapseWhitespace(ran)
	cited, _ = collapseWhitespace(cited)
	return cited != "" && strings.Contains(ran, cited)
}

var (
	commandSeparator  = regexp.MustCompile(`&&|\|\||[;|\n]`)
	commandAssignment = regexp.MustCompile(`^\w+=`)
	// commandWrappers start a segment without saying what it runs.
	commandWrappers = map[string]bool{"sudo": true, "env": true, "timeout": true, "nice": true, "time": true, "exec": true}
	// commandNoise are segments that prove nothing by themselves.
	commandNoise = map[string]bool{"": true, ".": true, "cd": true, "export": true, "set": true, "echo": true, "source": true, "true": true}
)

// ranSomethingLike reports whether any record shares a program or a file with
// the cited command. It is deliberately generous: a false alarm accuses an
// honest agent.
func ranSomethingLike(records []models.ShellCommandRecord, cited string) bool {
	words := commandSubjects(cited)
	if len(words) == 0 {
		return true
	}
	for _, record := range records {
		for _, field := range strings.FieldsFunc(record.Command, isCommandBoundary) {
			if words[path.Base(field)] {
				return true
			}
		}
	}
	return false
}

func isCommandBoundary(r rune) bool {
	return strings.ContainsRune(" \t\r\n;|&()<>'\"`=,:", r)
}

func commandSubjects(command string) map[string]bool {
	subjects := map[string]bool{}
	for _, segment := range commandSeparator.Split(command, -1) {
		programFound := false
		for _, word := range strings.Fields(segment) {
			word = strings.Trim(word, "()'\"`")
			if commandAssignment.MatchString(word) || strings.HasPrefix(word, "-") || commandWrappers[word] || strings.Trim(word, "0123456789smh") == "" {
				continue
			}
			base := path.Base(word)
			if !programFound {
				programFound = true
				if commandNoise[base] {
					break
				}
				subjects[base] = true
				continue
			}
			if path.Ext(base) != "" && base != "..." {
				subjects[base] = true
			}
		}
	}
	return subjects
}

// IndependentVerificationMissingError refuses a pass verdict for a critical path
// the reviewer did not run.
type IndependentVerificationMissingError struct{ CriterionID string }

func (e *IndependentVerificationMissingError) Error() string {
	return "independent_verification_missing: criterion=" + e.CriterionID +
		"; run it yourself and record it with verify_task_completion_criterion_kandev, then publish the verdict"
}

// CheckIndependentVerification requires current evidence from the reviewer's own
// session for every critical path that the user did not waive.
func (s *Service) CheckIndependentVerification(ctx context.Context, taskID, sessionID string) error {
	gate, err := s.GetTaskCompletionGate(ctx, taskID)
	if err != nil {
		return err
	}
	var ran []models.ShellCommandRecord
	reader, canRead := s.tasks.(shellCommandReader)
	if canRead {
		if ran, err = reader.ListSessionShellCommands(ctx, sessionID); err != nil {
			return err
		}
	}
	for _, criterion := range gate.Criteria {
		if !criterion.CriticalPath || criterion.State == models.CriterionStateWaived {
			continue
		}
		missing := criterion.State != models.CriterionStateVerified || sessionID == "" || criterion.VerifierID != sessionID
		if !missing && canRead && criterion.Evidence != nil && criterion.Evidence.Command != "" {
			missing = !ranSomethingLike(ran, criterion.Evidence.Command)
		}
		if missing {
			return &IndependentVerificationMissingError{CriterionID: criterion.ID}
		}
	}
	return nil
}

// ErrWaiverNotFromUser refuses a waiver that no user message supports.
var ErrWaiverNotFromUser = errors.New("waiver_not_from_user")

// checkWaiverQuote returns the user's own words. A waiver needs the message and
// an exact quote, so an unrelated message cannot be cited.
func (s *Service) checkWaiverQuote(ctx context.Context, taskID, messageID, quote string) (string, error) {
	message, err := userMessageIn(ctx, s.tasks, taskID, messageID)
	if err != nil {
		return "", err
	}
	if message == nil {
		return "", fmt.Errorf("%w: message %s was not sent by the user to this task", ErrWaiverNotFromUser, messageID)
	}
	exact, ok := quoteFrom(message.Content, quote)
	if !ok {
		return "", fmt.Errorf("%w: evidence.summary must quote message %s exactly", ErrWaiverNotFromUser, messageID)
	}
	return exact, nil
}

type reviewRoundRepo interface {
	LatestPlanApprovalAt(ctx context.Context, taskID string) (time.Time, error)
	SetReviewRoundQuestion(ctx context.Context, runID, pendingID string) error
}

// reviewRoundLimit is how many failed rounds pass before the user decides.
const reviewRoundLimit = 2

// RoundLimitReached reports whether enough reviews asked for changes since the
// plan was approved, or since the user last answered the round question.
func (s *ReviewService) RoundLimitReached(ctx context.Context, taskID string) (bool, error) {
	repo, ok := s.repo.(reviewRoundRepo)
	if !ok {
		return false, nil
	}
	since, err := repo.LatestPlanApprovalAt(ctx, taskID)
	if err != nil {
		return false, err
	}
	runs, err := s.repo.ListTaskReviewRuns(ctx, taskID, 0)
	if err != nil {
		return false, err
	}
	rounds := 0
	for _, run := range runs { // Newest first.
		if run.RoundQuestionID != "" || run.CreatedAt.Before(since) {
			break
		}
		if run.Verdict == models.ReviewVerdictChangesRequested {
			rounds++
		}
	}
	return rounds >= reviewRoundLimit, nil
}

// LinkRoundQuestion records which question a run raised.
func (s *ReviewService) LinkRoundQuestion(ctx context.Context, run *models.TaskReviewRun, pendingID string) error {
	repo, ok := s.repo.(reviewRoundRepo)
	if !ok {
		return errors.New("review rounds are unavailable")
	}
	if err := repo.SetReviewRoundQuestion(ctx, run.ID, pendingID); err != nil {
		return err
	}
	run.RoundQuestionID = pendingID
	s.publishRun(ctx, run)
	return nil
}

// LatestRoundQuestion returns the newest round question's bundle ID, or "".
func (s *ReviewService) LatestRoundQuestion(ctx context.Context, taskID string) (string, error) {
	runs, err := s.repo.ListTaskReviewRuns(ctx, taskID, 0)
	if err != nil {
		return "", err
	}
	for _, run := range runs {
		if run.RoundQuestionID != "" {
			return run.RoundQuestionID, nil
		}
	}
	return "", nil
}

func validateReviewVerdict(verdict models.ReviewVerdict, findings []ReviewFindingInput) error {
	switch verdict {
	case "":
		if len(findings) == 0 {
			return fmt.Errorf("%w: at least one finding is required", ErrInvalidReviewFinding)
		}
	case models.ReviewVerdictChangesRequested:
		if len(findings) == 0 {
			return fmt.Errorf("%w: changes_requested needs at least one finding", ErrInvalidReviewFinding)
		}
	case models.ReviewVerdictPass:
		for _, finding := range findings {
			severity := models.ReviewSeverity(strings.ToLower(strings.TrimSpace(finding.Severity)))
			if severity == models.ReviewSeverityBlocker || severity == models.ReviewSeverityMajor {
				return fmt.Errorf("%w: a pass cannot carry a blocker or major finding", ErrInvalidReviewFinding)
			}
		}
	default:
		return fmt.Errorf("%w: verdict must be pass or changes_requested", ErrInvalidReviewFinding)
	}
	return nil
}
