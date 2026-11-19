package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

// handleNotifyResource is the backend broker's fan-out target for in-session
// MCP subscriptions. A host without a matching subscriber is a successful
// no-op, so the contract under test is the accepted request shape.
func TestHandleNotifyResourceAcceptsURI(t *testing.T) {
	s := newTestServerWithMCP(t)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/mcp/resource-notify",
		bytes.NewReader([]byte(`{"uri":"tasks://task-1"}`)))
	request.Header.Set("Content-Type", "application/json")
	s.router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestHandleNotifyResourceRejectsMissingURI(t *testing.T) {
	s := newTestServerWithMCP(t)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/mcp/resource-notify",
		bytes.NewReader([]byte(`{"uri":""}`)))
	request.Header.Set("Content-Type", "application/json")
	s.router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", recorder.Code, recorder.Body.String())
	}
}
