// Fork-owned MCP resource-subscription registry.
//
// mcp-go tracks subscriptions only if the ClientSession implements
// SessionWithResourceSubscriptions, which the built-in SSE and streamable HTTP
// sessions do not. The transport host therefore owns its own
// sessionID → set(uri) map. It is written only by the authorized subscribe path
// in subscription_interceptor.go and read at every notification fan-out, so it
// doubles as the delivery boundary: a session receives a task update only for a
// URI it successfully subscribed to.
//
// Subscriptions are process-local and die with their host; nothing is
// persisted (see the design's Persistence section).
package mcp

import "sync"

// subscriptionRegistry maps one MCP session ID to the resource URIs it
// subscribed to.
type subscriptionRegistry struct {
	mu        sync.RWMutex
	bySession map[string]map[string]struct{}
}

func newSubscriptionRegistry() *subscriptionRegistry {
	return &subscriptionRegistry{bySession: make(map[string]map[string]struct{})}
}

// subscribe records one session's subscription to uri.
func (r *subscriptionRegistry) subscribe(sessionID, uri string) {
	if r == nil || sessionID == "" || uri == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	uris, ok := r.bySession[sessionID]
	if !ok {
		uris = make(map[string]struct{})
		r.bySession[sessionID] = uris
	}
	uris[uri] = struct{}{}
}

// unsubscribe removes one session's subscription to uri. Unsubscribing a URI
// that was never subscribed is a no-op, matching the MCP specification.
func (r *subscriptionRegistry) unsubscribe(sessionID, uri string) {
	if r == nil || sessionID == "" || uri == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	uris, ok := r.bySession[sessionID]
	if !ok {
		return
	}
	delete(uris, uri)
	if len(uris) == 0 {
		delete(r.bySession, sessionID)
	}
}

// clearSession drops every subscription held by one session. Called from the
// unregister-session hook so a closed transport leaves no stale recipients.
func (r *subscriptionRegistry) clearSession(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.bySession, sessionID)
}

// sessionsForURI returns the sessions currently subscribed to uri.
func (r *subscriptionRegistry) sessionsForURI(uri string) []string {
	if r == nil || uri == "" {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var sessions []string
	for sessionID, uris := range r.bySession {
		if _, ok := uris[uri]; ok {
			sessions = append(sessions, sessionID)
		}
	}
	return sessions
}
