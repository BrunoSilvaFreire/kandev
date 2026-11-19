package clarification

import (
	"errors"

	"github.com/kandev/kandev/internal/clarification/protocol"
)

// Answer actor kinds, re-exported so clarification callers do not import the
// protocol package directly.
const (
	AnswerActorHuman    = protocol.AnswerActorHuman
	AnswerActorDelegate = protocol.AnswerActorDelegate
)

// AnswerActor identifies the principal that answered a bundle. See the
// protocol definition for the field contract.
type AnswerActor = protocol.AnswerActor

// ErrDelegatedBundleNotApproval is returned when a delegate targets a bundle
// that is not an approval request. It is refused before the claim so the
// bundle stays pending.
var ErrDelegatedBundleNotApproval = errors.New("delegated answers require an approval bundle")

// ErrDelegatedAnswersUnsupported is returned when the configured clarification
// store cannot persist a delegated decision atomically with the claim. That is
// a wiring failure, never a reason to claim without an audit row.
var ErrDelegatedAnswersUnsupported = errors.New("clarification store does not support delegated answers")
