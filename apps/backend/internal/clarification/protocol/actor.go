package protocol

// Answer actor kinds. The zero kind is treated as human by the repository so
// existing callers keep their historical behavior.
const (
	AnswerActorHuman    = "human"
	AnswerActorDelegate = "delegate"
)

// AnswerActor identifies the principal that answered a clarification bundle.
// It lives in the protocol package so the clarification layer and the
// repository that enforces delegated authority share one definition without
// importing each other.
//
// A human answer carries the authenticated user. A delegate answer carries the
// grant and the server-derived delegate session. The resolver fills Decision
// and Reason from the validated approval outcome, and reserves DecisionID, so
// the repository never trusts a handler-supplied decision.
type AnswerActor struct {
	Kind      string
	UserID    string
	GrantID   string
	SessionID string
	Decision  string
	Reason    string
	// DecisionID is reserved by the resolver for a delegated answer so the
	// audit row, the subject effect, and the delivered outcome share one ID.
	// The repository inserts the row with this ID; a rollback leaves it unused.
	DecisionID        string
	DelegateProfileID string
	DelegatorUserID   string
}

// IsDelegate reports whether the actor answers under a delegation grant.
func (a AnswerActor) IsDelegate() bool { return a.Kind == AnswerActorDelegate }
