package delegation

import (
	"errors"
	"fmt"
)

// Stable refusal codes returned to MCP callers. They are part of the public
// contract: the tool surfaces them verbatim, and tests assert on them. Keep
// this set closed; do not reuse a code for a different meaning.
const (
	CodeMissing                      = "delegation_missing"
	CodeRevoked                      = "delegation_revoked"
	CodeExpired                      = "delegation_expired"
	CodeSubjectNotAllowed            = "delegation_subject_not_allowed"
	CodePolicyRefused                = "delegation_policy_refused"
	CodeSelfApprovalRefused          = "delegation_self_approval_refused"
	CodeSubjectAuthorshipUnavailable = "delegation_subject_authorship_unavailable"
	CodeDelegateTaskMismatch         = "delegation_delegate_task_mismatch"
	CodeBundleNotApproval            = "delegation_bundle_not_approval"
	CodeGrantRequiresHuman           = "delegation_grant_requires_human"
	CodeInvalidGrant                 = "delegation_invalid_grant"
	CodeInvalidRequest               = "delegation_invalid_request"
	CodeNotFound                     = "delegation_not_found"
	CodeDisabled                     = "delegation_disabled"
)

// Refusal is a typed delegation failure. It carries the stable code the MCP
// surface returns and a human-readable message that never includes a secret or
// an agent-controlled identity claim.
type Refusal struct {
	Code    string
	Message string
}

func (r *Refusal) Error() string {
	if r == nil {
		return "delegation refused"
	}
	return fmt.Sprintf("%s: %s", r.Code, r.Message)
}

// NewRefusal builds a typed refusal.
func NewRefusal(code, format string, args ...interface{}) *Refusal {
	return &Refusal{Code: code, Message: fmt.Sprintf(format, args...)}
}

// AsRefusal returns the typed refusal carried by err, if any.
func AsRefusal(err error) (*Refusal, bool) {
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refusal, true
	}
	return nil, false
}

// IsRefusal reports whether err is a typed delegation refusal with code.
func IsRefusal(err error, code string) bool {
	refusal, ok := AsRefusal(err)
	return ok && refusal.Code == code
}
