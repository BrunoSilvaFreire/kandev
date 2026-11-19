// Resource authorization for the MCP task-state resource channel.
//
// The transport host authenticates a client but cannot decide whether that
// client may see a task: the task service owns that rule. The default
// implementation therefore round-trips the shared
// mcp.resource.authorize_subscribe action through the existing BackendClient.
//
// Both hosts use the same shape, with the identity attached by whatever path
// already owns it:
//
//   - the external endpoint dispatches in-process with the request context, so
//     the PAT identity placed there by the auth middleware is what the task
//     service authorizes; and
//   - agentctl forwards over the agent stream, where the backend derives the
//     task-owner principal from the registered execution.
//
// The interface exists so tests can inject a decision without a backend, and so
// a future host can supply a local rule.
package mcp

import (
	"context"
	"errors"

	ws "github.com/kandev/kandev/pkg/websocket"
)

// ResourceAuthorizer decides whether the caller may read or subscribe to one
// task resource URI. It returns nil when the resource is visible.
type ResourceAuthorizer interface {
	AuthorizeSubscribe(ctx context.Context, uri string) error
}

// ErrResourceNotVisible is the single denial for a foreign task and for a task
// that does not exist. Callers must not distinguish the two.
var ErrResourceNotVisible = errors.New("task resource is not visible to this caller")

// backendResourceAuthorizer applies the backend's workspace read rule through
// the MCP transport's existing backend bridge.
type backendResourceAuthorizer struct {
	backend BackendClient
}

// AuthorizeSubscribe asks the backend whether the caller may see uri's task.
func (a backendResourceAuthorizer) AuthorizeSubscribe(ctx context.Context, uri string) error {
	if a.backend == nil {
		return errors.New("resource authorization is unavailable")
	}
	if err := a.backend.RequestPayload(ctx, ws.ActionMCPResourceAuthorizeSubscribe,
		map[string]string{"uri": uri}, nil); err != nil {
		var backendErr *BackendError
		if errors.As(err, &backendErr) && backendErr.Code == ws.ErrorCodeNotFound {
			return ErrResourceNotVisible
		}
		return err
	}
	return nil
}

// WithResourceAuthorizer replaces the authorization decision (tests, or a host
// with a local rule).
func WithResourceAuthorizer(authorizer ResourceAuthorizer) ServerOption {
	return func(s *Server) {
		s.authorizer = authorizer
	}
}
