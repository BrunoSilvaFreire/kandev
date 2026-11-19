package clarification

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kandev/kandev/internal/common/logger"
	taskmodels "github.com/kandev/kandev/internal/task/models"
)

// actorRecordingCreator records the actor the resolver passes into the durable
// claim, then delegates to the existing test store.
type actorRecordingCreator struct {
	*resolverDeliveryMessageCreator
	actor AnswerActor
	calls int
}

func (c *actorRecordingCreator) CompleteActiveClarificationBundleWithActor(
	ctx context.Context,
	pendingID, status string,
	responses map[string]interface{},
	actor AnswerActor,
) ([]*taskmodels.Message, bool, error) {
	c.actor = actor
	c.calls++
	return c.CompleteActiveClarificationBundle(ctx, pendingID, status, responses)
}

func approvalBundleMessage(pendingID, messageID string) *taskmodels.Message {
	question := ApprovalQuestion("Approve the plan")
	options := make([]any, 0, len(question.Options))
	for _, option := range question.Options {
		options = append(options, map[string]any{
			"option_id": option.ID, "label": option.Label, "description": option.Description,
		})
	}
	return &taskmodels.Message{
		ID:            messageID,
		TaskID:        "task-1",
		TaskSessionID: "session-1",
		TurnID:        "turn-1",
		Metadata: map[string]any{
			metaPendingIDKey:  pendingID,
			metaQuestionIDKey: ApprovalQuestionID,
			metaStatusKey:     string(StatusPending),
			metaQuestionKey: map[string]any{
				"id": ApprovalQuestionID, "title": question.Title, "prompt": question.Prompt,
				"options": options,
			},
			"approval": &ApprovalMeta{
				Subject: ApprovalSubjectTaskPlan, Title: "Approve the plan", VersionAtRequest: "v1",
			},
		},
	}
}

func newActorResolver(t *testing.T, pendingID string, messages []*taskmodels.Message) (*Resolver, *actorRecordingCreator, *stubMessageStore) {
	t.Helper()
	store := NewStore(time.Minute)
	repo := &stubMessageStore{messages: map[string][]*taskmodels.Message{pendingID: messages}}
	creator := &actorRecordingCreator{resolverDeliveryMessageCreator: &resolverDeliveryMessageCreator{repo: repo}}
	eventBus := &stubEventBus{}
	resolver := NewResolver(store, repo, creator, &stubAuthorizer{}, eventBus, eventBus, nil, logger.Default())
	return resolver, creator, repo
}

func TestResolveBundleWithActorPassesServerDerivedActor(t *testing.T) {
	const pendingID = "pending-delegate-actor"
	message := approvalBundleMessage(pendingID, "message-delegate-actor")
	resolver, creator, _ := newActorResolver(t, pendingID, []*taskmodels.Message{message})
	resolver.store.CreateRequest(&Request{
		PendingID: pendingID, SessionID: "session-1", TaskID: "task-1",
		Questions: []Question{ApprovalQuestion("Approve the plan")},
		Approval:  &ApprovalMeta{Subject: ApprovalSubjectTaskPlan, VersionAtRequest: "v1"},
	})
	waitEntered := make(chan struct{}, 1)
	resolver.store.SetOnWaitEntered(func(string) { waitEntered <- struct{}{} })
	waitDone := make(chan error, 1)
	go func() {
		_, err := resolver.store.WaitForResponse(context.Background(), pendingID)
		waitDone <- err
	}()
	<-waitEntered
	resolver.store.SetOnWaitEntered(nil)
	actor := AnswerActor{Kind: AnswerActorDelegate, GrantID: "grant-1", SessionID: "session-delegate"}
	outcome := Outcome{Answers: []Answer{{
		QuestionID: ApprovalQuestionID, SelectedOptions: []string{ApprovalDecisionApprove},
		CustomText: "Reviewed the plan and it is complete.",
	}}}
	resolution, claimed, err := resolver.ResolveBundleWithActor(context.Background(), pendingID, outcome, actor)
	if err != nil {
		t.Fatalf("resolve with delegate actor: %v", err)
	}
	if !claimed || resolution == nil {
		t.Fatalf("claimed = %v resolution = %+v", claimed, resolution)
	}
	if creator.calls != 1 {
		t.Fatalf("actor-aware claim calls = %d", creator.calls)
	}
	if creator.actor.Kind != AnswerActorDelegate || creator.actor.GrantID != "grant-1" ||
		creator.actor.SessionID != "session-delegate" || creator.actor.Decision != ApprovalDecisionApprove ||
		creator.actor.DecisionID == "" || creator.actor.Reason == "" {
		t.Fatalf("resolver actor = %+v", creator.actor)
	}
	if waitErr := <-waitDone; waitErr != nil {
		t.Fatalf("live waiter: %v", waitErr)
	}
	if resolution.Response == nil || resolution.Response.Approval == nil ||
		resolution.Response.Approval.ActorKind != AnswerActorDelegate ||
		resolution.Response.Approval.DecisionID != creator.actor.DecisionID ||
		resolution.Response.Approval.DelegationID != "grant-1" {
		t.Fatalf("delivered attribution = %+v", resolution.Response)
	}
}

func TestResolveBundleWithActorRefusesNonApprovalBundle(t *testing.T) {
	const pendingID = "pending-delegate-question"
	message := resolverDeliveryMessage(pendingID, "message-delegate-question", "turn-1")
	resolver, creator, repo := newActorResolver(t, pendingID, []*taskmodels.Message{message})
	actor := AnswerActor{Kind: AnswerActorDelegate, GrantID: "grant-1", SessionID: "session-delegate"}
	_, claimed, err := resolver.ResolveBundleWithActor(
		context.Background(), pendingID, resolverAnswer(), actor,
	)
	if !errors.Is(err, ErrDelegatedBundleNotApproval) || claimed {
		t.Fatalf("non-approval delegate answer = claimed %v err %v", claimed, err)
	}
	if creator.calls != 0 {
		t.Fatal("non-approval delegate answer reached the claim")
	}
	if got := stringFromMetadata(repo.messages[pendingID][0].Metadata, metaStatusKey); got != string(StatusPending) {
		t.Fatalf("bundle status = %q, want pending", got)
	}
}
