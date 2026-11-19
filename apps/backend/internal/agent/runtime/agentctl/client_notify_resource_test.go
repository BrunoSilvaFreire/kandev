package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The in-session resource notification is a control call in the same shape as
// the existing plugin-tools push, and it reports the drop accounting the broker
// needs.
func TestNotifyResourcePostsURIAndReportsOutcome(t *testing.T) {
	var gotPath, gotMethod string
	var gotBody map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"uri":"tasks://task-1","delivered":1,"dropped":2}`))
	}))
	defer server.Close()

	c := newClient(server.URL, newTestLogger())
	delivered, dropped, err := c.NotifyResource(context.Background(), "tasks://task-1")
	if err != nil {
		t.Fatalf("NotifyResource: %v", err)
	}
	if gotPath != "/api/v1/mcp/resource-notify" || gotMethod != http.MethodPost {
		t.Fatalf("request = %s %s", gotMethod, gotPath)
	}
	if gotBody["uri"] != "tasks://task-1" {
		t.Fatalf("body = %v", gotBody)
	}
	if delivered != 1 || dropped != 2 {
		t.Fatalf("outcome = (%d, %d), want (1, 2)", delivered, dropped)
	}
}

func TestNotifyResourceReportsFailureStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer server.Close()

	c := newClient(server.URL, newTestLogger())
	if _, _, err := c.NotifyResource(context.Background(), "tasks://task-1"); err == nil {
		t.Fatal("expected an error for a failing agentctl")
	}
}
