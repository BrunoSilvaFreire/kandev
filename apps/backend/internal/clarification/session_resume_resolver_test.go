package clarification

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/common/logger"
	taskmodels "github.com/kandev/kandev/internal/task/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sessionResumeCall struct {
	callerTaskID, approvalID, decision string
}

type recordingSessionResumeHandler struct {
	calls       []sessionResumeCall
	expireCalls []string
	err         error
}

func (h *recordingSessionResumeHandler) ResolveSessionResumeApproval(
	_ context.Context, callerTaskID, approvalID, decision string,
) error {
	h.calls = append(h.calls, sessionResumeCall{callerTaskID, approvalID, decision})
	return h.err
}

func (h *recordingSessionResumeHandler) ExpireSessionResumeApproval(
	_ context.Context, callerTaskID, approvalID string,
) error {
	h.expireCalls = append(h.expireCalls, callerTaskID+":"+approvalID)
	return h.err
}

func sessionResumeDeliveryMessage(pendingID, messageID string, expiresAt time.Time) *taskmodels.Message {
	q := SessionResumeQuestion()
	options := make([]any, len(q.Options))
	for i, opt := range q.Options {
		options[i] = map[string]any{"option_id": opt.ID, "label": opt.Label, "description": opt.Description}
	}
	return &taskmodels.Message{
		ID:            messageID,
		TaskID:        "target-task",
		TaskSessionID: "target-session",
		Metadata: map[string]any{
			metaPendingIDKey:  pendingID,
			metaQuestionIDKey: SessionResumeQuestionID,
			metaStatusKey:     string(StatusPending),
			"session_resume": &SessionResumeMeta{
				ApprovalID:      pendingID,
				CallerTaskID:    "caller-task",
				CallerSessionID: "caller-session",
				TargetTaskID:    "target-task",
				TargetSessionID: "target-session",
				RequestedAt:     time.Now().UTC().Format(time.RFC3339),
				ExpiresAt:       expiresAt.UTC().Format(time.RFC3339),
			},
			metaQuestionKey: map[string]any{
				"id": SessionResumeQuestionID, "title": q.Title, "prompt": q.Prompt, "options": options,
			},
		},
	}
}

func newSessionResumeResolverFixture(
	t *testing.T,
	pendingID string,
	expiresAt time.Time,
) (*Resolver, *resolverDeliveryMessageCreator, *stubEventBus, *recordingSessionResumeHandler) {
	t.Helper()
	repo := &stubMessageStore{messages: map[string][]*taskmodels.Message{
		pendingID: {sessionResumeDeliveryMessage(pendingID, "message-1", expiresAt)},
	}}
	creator := &resolverDeliveryMessageCreator{repo: repo}
	eventBus := &stubEventBus{}
	resolver := NewResolver(NewStore(time.Minute), repo, creator, &stubAuthorizer{}, eventBus, eventBus, nil, logger.Default())
	handler := &recordingSessionResumeHandler{}
	resolver.SetSessionResumeSupport(handler)
	return resolver, creator, eventBus, handler
}

func sessionResumeOutcome(decision string) Outcome {
	return Outcome{Answers: []Answer{{
		QuestionID:      SessionResumeQuestionID,
		SelectedOptions: []string{decision},
	}}}
}

func TestResolverSessionResumeForwardsApprovalWithoutAgentDelivery(t *testing.T) {
	const pendingID = "pending-resume-forward"
	resolver, _, eventBus, handler := newSessionResumeResolverFixture(t, pendingID, time.Now().Add(time.Hour))

	resolution, claimed, err := resolver.ResolveBundle(context.Background(), pendingID, sessionResumeOutcome(SessionResumeDecisionApprove))

	require.NoError(t, err)
	require.True(t, claimed)
	require.NotNil(t, resolution)
	require.Len(t, handler.calls, 1)
	assert.Equal(t, "caller-task", handler.calls[0].callerTaskID)
	assert.Equal(t, pendingID, handler.calls[0].approvalID)
	assert.Equal(t, SessionResumeDecisionApprove, handler.calls[0].decision)
	assert.Empty(t, eventBus.resumeRequests, "a session resume bundle must not deliver text to the target agent")
}

func TestResolverSessionResumeRejectForwardsReject(t *testing.T) {
	const pendingID = "pending-resume-reject"
	resolver, _, _, handler := newSessionResumeResolverFixture(t, pendingID, time.Now().Add(time.Hour))

	_, _, err := resolver.ResolveBundle(context.Background(), pendingID, sessionResumeOutcome(SessionResumeDecisionReject))

	require.NoError(t, err)
	require.Len(t, handler.calls, 1)
	assert.Equal(t, SessionResumeDecisionReject, handler.calls[0].decision)
}

func TestResolverSessionResumeExpiryIsTerminalBeforeClaim(t *testing.T) {
	const pendingID = "pending-resume-expired"
	resolver, _, _, handler := newSessionResumeResolverFixture(t, pendingID, time.Now().Add(-time.Hour))

	resolution, claimed, err := resolver.ResolveBundle(context.Background(), pendingID, sessionResumeOutcome(SessionResumeDecisionApprove))

	require.NoError(t, err)
	require.True(t, claimed)
	require.NotNil(t, resolution)
	assert.Equal(t, string(StatusExpired), resolution.Status)
	assert.Empty(t, handler.calls, "an expired request must not execute")
	require.Len(t, handler.expireCalls, 1)
}

func TestResolverSessionResumeHandlerErrorRestoresClaim(t *testing.T) {
	const pendingID = "pending-resume-error"
	resolver, creator, _, handler := newSessionResumeResolverFixture(t, pendingID, time.Now().Add(time.Hour))
	handler.err = errors.New("orchestrator failed")

	_, claimed, err := resolver.ResolveBundle(context.Background(), pendingID, sessionResumeOutcome(SessionResumeDecisionApprove))

	require.Error(t, err)
	require.True(t, claimed)
	assert.Equal(t, 1, creator.restoreCalls, "the claim is restored so the human can retry")
}

func TestSessionResumeValidationRejectsMalformedBundle(t *testing.T) {
	questions := []Question{{ID: SessionResumeQuestionID, Options: []Option{{ID: SessionResumeDecisionApprove}}}}
	err := validateSessionResumeBundle(questions, &SessionResumeMeta{ApprovalID: "a", CallerTaskID: "c", TargetSessionID: "t"})
	require.Error(t, err, "the reject option is required")
}
