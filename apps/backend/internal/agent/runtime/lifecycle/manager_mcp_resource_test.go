package lifecycle

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	agentctl "github.com/kandev/kandev/internal/agent/runtime/agentctl"
)

// NotifyMCPResourceForTask is the in-session delivery boundary. Its accounting is
// what lets the broker record a real drop instead of assuming a successful
// fan-out, so each outcome is pinned here: accepted with subscriber drops, and a
// delivery call that never completed.
func TestNotifyMCPResourceForTaskCountsDeliveryOutcomes(t *testing.T) {
	delivered, dropped, failed := runResourceFanOut(t, `{"uri":"tasks://task-1","delivered":2,"dropped":1}`)
	if delivered != 2 || dropped != 1 || failed != 0 {
		t.Fatalf("outcome = (%d, %d, %d), want (2, 1, 0)", delivered, dropped, failed)
	}

	delivered, dropped, failed = runResourceFanOut(t, "") // the fake agentctl fails
	if delivered != 0 || dropped != 0 || failed != 1 {
		t.Fatalf("failed outcome = (%d, %d, %d), want (0, 0, 1)", delivered, dropped, failed)
	}
}

func runResourceFanOut(t *testing.T, responseBody string) (delivered, dropped, failed int) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if responseBody == "" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(responseBody))
	}))
	t.Cleanup(server.Close)

	log := newNopLogger(t)
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	host, portText, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatalf("split server host: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse server port: %v", err)
	}
	store := NewExecutionStore()
	if err := store.Add(&AgentExecution{
		ID: "exec-1", TaskID: "task-1", SessionID: "session-1",
		agentctl: agentctl.NewClient(host, port, log),
	}); err != nil {
		t.Fatalf("add execution: %v", err)
	}
	manager := &Manager{executionStore: store, logger: log}

	delivered, dropped, failed = manager.NotifyMCPResourceForTask(context.Background(), "task-1", "tasks://task-1")
	return delivered, dropped, failed
}
