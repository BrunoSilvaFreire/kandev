// Resource-request interceptor for the MCP task-state resource channel.
//
// mcp-go cannot reject a resources/subscribe request: handleSubscribe returns
// EmptyResult unless the ClientSession implements
// SessionWithResourceSubscriptionsErr, which the built-in SSE and streamable
// HTTP sessions do not. A resource handler error is also forced to -32603, so
// resources/read cannot return the MCP "not found" code either.
//
// Both refusals therefore happen in front of the transport, in one JSON-RPC
// aware wrapper that:
//
//   - validates the tasks://{task_id} / tasks://board form (INVALID_PARAMS),
//   - authorizes the caller through ResourceAuthorizer (a foreign task and a
//     miss are the same RESOURCE_NOT_FOUND), and
//   - records subscribe/unsubscribe in the fork-owned registry before mcp-go
//     acknowledges them.
//
// Everything else, and every non-resource method, delegates unchanged.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"go.uber.org/zap"
)

const (
	resourceMethodSubscribe     = "resources/subscribe"
	resourceMethodUnsubscribe   = "resources/unsubscribe"
	resourceMethodRead          = "resources/read"
	resourceMethodList          = "resources/list"
	resourceMethodTemplatesList = "resources/templates/list"

	// maxInterceptedResourceBodyBytes bounds the request peek. A larger body is
	// delegated unread rather than buffered.
	maxInterceptedResourceBodyBytes = 4 << 20

	resourceMalformedURIMessage = "uri must match tasks://{task_id} or tasks://board"
	resourceNotVisibleMessage   = "task resource is not visible to this caller"
	resourceUnavailableMessage  = "resource authorization failed"
	// resourceUnsupportedMessage mirrors mcp-go's own wording for a method
	// whose capability is not enabled, so a profile outside the channel's scope
	// answers exactly as a resources-less server does.
	resourceUnsupportedMessage = "resources not supported"

	// Denial-rule labels are a closed set.
	denialRuleMalformedURI = "malformed_uri"
	denialRuleNotVisible   = "not_visible"
)

// resourceRequestEnvelope is the JSON-RPC shape the interceptor needs: the
// method, the request id for error framing, and the resource URI.
type resourceRequestEnvelope struct {
	Method string          `json:"method"`
	ID     json.RawMessage `json:"id"`
	Params struct {
		URI string `json:"uri"`
	} `json:"params"`
}

// responseID returns the id to echo in an error response, defaulting to null
// when the request had none.
func (e resourceRequestEnvelope) responseID() json.RawMessage {
	if len(e.ID) == 0 {
		return json.RawMessage("null")
	}
	return e.ID
}

// interceptStreamableHTTP wraps the POST /mcp handler.
func (s *Server) interceptStreamableHTTP(next http.Handler) http.Handler {
	return s.interceptResourceRequests(next, false)
}

// interceptedCurrentStreamableHTTP resolves the live streamable transport at
// request time and puts the resource interceptor in front of it, so a
// reconfiguration swap keeps serving and keeps rejecting resource requests the
// same way.
func (s *Server) interceptedCurrentStreamableHTTP() http.Handler {
	s.mu.RLock()
	transport := s.httpServer
	s.mu.RUnlock()
	return s.interceptStreamableHTTP(compatibleStreamableHTTPHandler(transport))
}

// interceptSSEMessage wraps the POST /message (SSE transport) handler.
func (s *Server) interceptSSEMessage(next http.Handler) http.Handler {
	return s.interceptResourceRequests(next, true)
}

// interceptResourceRequests applies the resource rules before the transport
// dispatches. The request body is buffered and restored so delegated requests
// are byte-identical to an unwrapped handler's input.
func (s *Server) interceptResourceRequests(next http.Handler, sse bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		envelope, body, ok := peekResourceRequest(r)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if !s.gateResourceRequest(w, r, envelope, body, sse) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// gateResourceRequest validates, authorizes, and records one resource request.
// It returns false when the request was refused (the response is already
// written); true means the caller must delegate to the transport.
func (s *Server) gateResourceRequest(
	w http.ResponseWriter,
	r *http.Request,
	envelope resourceRequestEnvelope,
	body []byte,
	sse bool,
) bool {
	if !s.resourcesEnabled() {
		// The profile surface does not expose task state (Office, Automation,
		// configuration, managed conversation, or a session that switched away
		// from a task surface). Refuse every resource method with the same code
		// and message an MCP server without the capability returns.
		s.refuseResourceRequest(w, transportSessionID(r, sse), envelope, sse,
			mcp.METHOD_NOT_FOUND, resourceUnsupportedMessage)
		return false
	}
	if envelope.Method == resourceMethodList || envelope.Method == resourceMethodTemplatesList {
		// Listing carries no URI to validate or authorize; the transport
		// answers from the registrations gated by the surface above.
		return true
	}
	sessionID := transportSessionID(r, sse)
	taskID, board, isTaskResource := parseTaskResourceURI(envelope.Params.URI)
	countDenial := envelope.Method != resourceMethodRead
	if !isTaskResource {
		if countDenial {
			// Only subscribe/unsubscribe must name a task-resource URI. A read
			// elsewhere delegates so mcp-go answers with its own not-found.
			s.logger.Debug("MCP resource request refused",
				zap.String("rule", denialRuleMalformedURI), zap.String("uri", envelope.Params.URI))
			s.refuseResourceRequest(w, sessionID, envelope, sse, mcp.INVALID_PARAMS, resourceMalformedURIMessage)
			recordResourceSubscribeDenied(denialRuleMalformedURI)
			return false
		}
		return true
	}
	if !board {
		if err := s.authorizeResourceRequest(r.Context(), taskID); err != nil {
			s.refuseAuthorization(w, sessionID, envelope, sse, err, notFoundCode(r, body), countDenial)
			return false
		}
	}
	// The registry is written only after authorization succeeded.
	switch envelope.Method {
	case resourceMethodSubscribe:
		s.subscriptions.subscribe(sessionID, envelope.Params.URI)
	case resourceMethodUnsubscribe:
		s.subscriptions.unsubscribe(sessionID, envelope.Params.URI)
	}
	if sessionID == "" && envelope.Method == resourceMethodSubscribe {
		// A stateless (modern) caller has no session to notify. The subscribe is
		// still acknowledged; delivery is gated on registry membership, and
		// there is no membership without a session.
		s.logger.Debug("MCP resource subscription has no transport session",
			zap.String("uri", envelope.Params.URI))
	}
	return true
}

// authorizeResourceRequest applies the caller-visibility rule to one task.
func (s *Server) authorizeResourceRequest(ctx context.Context, taskID string) error {
	if s.authorizer == nil {
		return errors.New("resource authorization is unavailable")
	}
	return s.authorizer.AuthorizeSubscribe(ctx, taskURI(taskID))
}

// refuseAuthorization frames an authorization failure. A not-visible denial and
// a miss share one message and code so the error never reveals whether the task
// exists; any other failure is an internal error and is not counted against a
// named denial rule.
func (s *Server) refuseAuthorization(
	w http.ResponseWriter,
	sessionID string,
	envelope resourceRequestEnvelope,
	sse bool,
	err error,
	notFoundCode int,
	countDenial bool,
) {
	if errors.Is(err, ErrResourceNotVisible) {
		if countDenial {
			recordResourceSubscribeDenied(denialRuleNotVisible)
			s.logger.Debug("MCP resource request refused",
				zap.String("rule", denialRuleNotVisible), zap.String("uri", envelope.Params.URI))
		}
		s.refuseResourceRequest(w, sessionID, envelope, sse, notFoundCode, resourceNotVisibleMessage)
		return
	}
	s.logger.Warn("MCP resource authorization failed",
		zap.String("uri", envelope.Params.URI), zap.Error(err))
	s.refuseResourceRequest(w, sessionID, envelope, sse, mcp.INTERNAL_ERROR, resourceUnavailableMessage)
}

// refuseResourceRequest writes the JSON-RPC error for the transport in use.
//
// Streamable HTTP gets HTTP 200 with a JSON-RPC error body. The SSE transport
// has already handed the client a 202 for its POST, so the error is pushed onto
// the session's event stream and the POST is acknowledged.
func (s *Server) refuseResourceRequest(
	w http.ResponseWriter,
	sessionID string,
	envelope resourceRequestEnvelope,
	sse bool,
	code int,
	message string,
) {
	response := map[string]any{
		"jsonrpc": mcp.JSONRPC_VERSION,
		"id":      envelope.responseID(),
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	}
	if sse {
		if sessionID != "" && s.sseServer != nil {
			if err := s.sseServer.SendEventToSession(sessionID, response); err == nil {
				w.WriteHeader(http.StatusAccepted)
				return
			}
		}
		// The session's stream is gone, so the refusal cannot be framed as a
		// JSON-RPC response. Surface it as a transport error instead of a
		// silently acknowledged request.
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(response)
}

// peekResourceRequest buffers one POST body long enough to read the JSON-RPC
// method, then restores it. It returns false for anything this interceptor does
// not own, including oversized and non-resource requests, which must delegate
// byte-identically.
func peekResourceRequest(r *http.Request) (resourceRequestEnvelope, []byte, bool) {
	if r.Method != http.MethodPost || r.Body == nil {
		return resourceRequestEnvelope{}, nil, false
	}
	if r.ContentLength > maxInterceptedResourceBodyBytes {
		return resourceRequestEnvelope{}, nil, false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxInterceptedResourceBodyBytes+1))
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || len(body) > maxInterceptedResourceBodyBytes {
		return resourceRequestEnvelope{}, nil, false
	}
	var envelope resourceRequestEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return resourceRequestEnvelope{}, nil, false
	}
	switch envelope.Method {
	case resourceMethodSubscribe, resourceMethodUnsubscribe, resourceMethodRead,
		resourceMethodList, resourceMethodTemplatesList:
		return envelope, body, true
	default:
		return resourceRequestEnvelope{}, nil, false
	}
}

// transportSessionID resolves the transport's own session identifier. It is the
// registry key, not a Kandev session.
func transportSessionID(r *http.Request, sse bool) string {
	if sse {
		return r.URL.Query().Get("sessionId")
	}
	return r.Header.Get(server.HeaderKeySessionID)
}

// notFoundCode picks the era's not-found code: 2026-07-28 aligned resource
// lookup failures with JSON-RPC InvalidParams, earlier revisions use -32002.
func notFoundCode(r *http.Request, body []byte) int {
	if requestIsModern(r, body) {
		return mcp.INVALID_PARAMS
	}
	return mcp.RESOURCE_NOT_FOUND
}

// requestIsModern reports whether the request declares the stateless protocol
// era.
func requestIsModern(r *http.Request, body []byte) bool {
	if version := r.Header.Get(server.HeaderKeyProtocolVersion); version != "" {
		return mcp.IsModernProtocol(version)
	}
	var probe struct {
		Params struct {
			Meta map[string]any `json:"_meta"`
		} `json:"params"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return false
	}
	version, _ := probe.Params.Meta["io.modelcontextprotocol/protocolVersion"].(string)
	return mcp.IsModernProtocol(version)
}
