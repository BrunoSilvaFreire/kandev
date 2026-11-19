package service

import (
	"bytes"
	"context"
	"expvar"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/events"
	"github.com/kandev/kandev/internal/events/bus"
	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	"github.com/kandev/kandev/internal/mcp/resourcebroker"
	mcpserver "github.com/kandev/kandev/internal/mcp/server"
	wfmodels "github.com/kandev/kandev/internal/workflow/models"
	v1 "github.com/kandev/kandev/pkg/api/v1"
)

// Acceptance A6 and A10: bounded delivery and exactly-one notification under a
// real task move.
//
// The plan requires a real move — not a synthetic event — with a filled
// subscriber channel, and it requires the move to complete promptly while
// mcp_resource_drop_total accounts for the lost notification. This file lives in
// the task service package because that is where the real move fixture is; the
// broker, the MCP transport, and the 100-slot session channel are the production
// ones.
//
// The move targets a terminal step so it changes the task's state: MoveTask then
// publishes task.state_changed and task.moved for the same ledger transition,
// which is the pair A10 requires coalescing into one notification. A bus probe
// asserts both events really fired, so the test cannot pass trivially on a
// state-preserving move.
const a6ResourceTaskID = "task-a6-move"

func TestAcceptanceA6TaskMoveUnderBackpressureStillCompletes(t *testing.T) {
	ctx := context.Background()
	svc, _, repo := createTestService(t)
	seedMoveWorkflows(t, ctx, repo)
	seedMoveSteps(svc)
	createMoveTask(t, ctx, repo, a6ResourceTaskID, "wf-source", "step-source", nil)
	// A terminal step makes the move change the task's state, which is what
	// makes MoveTask publish both coalescable events.
	svc.workflowStepGetter.(*fakeWorkflowStepGetter).steps["step-a6-done"] = &wfmodels.WorkflowStep{
		ID: "step-a6-done", WorkflowID: "wf-source", Name: "Done", Position: 3, CompleteTaskOnEnter: true,
	}

	// A real bus the broker can subscribe to (the fixture's default is a mock).
	eventBus := bus.NewMemoryEventBus(svc.logger)
	t.Cleanup(eventBus.Close)
	svc.eventBus = eventBus

	srv, baseURL := newResourceAcceptanceServer(t, svc.logger)
	sessionID := initializeResourceSession(t, baseURL)
	uri := resourcebroker.TaskURI(a6ResourceTaskID)
	subscribeResource(t, baseURL, sessionID, uri)
	fillSessionChannel(t, srv, uri)

	broker := resourcebroker.New(resourcebroker.Options{
		Bus:      eventBus,
		External: srv,
		Logger:   svc.logger,
	})
	if err := broker.Start(ctx); err != nil {
		t.Fatalf("start broker: %v", err)
	}
	t.Cleanup(broker.Stop)

	probe := subscribeMoveProbe(t, eventBus)
	notifyBefore := a6Counter(t, "mcp_resource_notify_total", "surface=external")
	dropsBefore := a6Counter(t, "mcp_resource_drop_total", "reason=subscriber_full")

	start := time.Now()
	if _, err := svc.MoveTask(ctx, a6ResourceTaskID, "wf-source", "step-a6-done", 0); err != nil {
		t.Fatalf("move task: %v", err)
	}
	elapsed := time.Since(start)

	// Latency and delivery outcome are separate assertions: the move must not
	// wait for delivery, and the broker's worker publishes asynchronously.
	if elapsed > 2*time.Second {
		t.Fatalf("move took %v with a backpressured subscriber; it must not wait for delivery", elapsed)
	}
	awaitA6Counter(t, "mcp_resource_notify_total", "surface=external", notifyBefore+1)
	awaitA6Counter(t, "mcp_resource_drop_total", "reason=subscriber_full", dropsBefore+1)

	// One move, one notification: no second delivery may follow the pair.
	time.Sleep(400 * time.Millisecond)
	if got := a6Counter(t, "mcp_resource_notify_total", "surface=external"); got != notifyBefore+1 {
		t.Fatalf("one move must publish exactly one notification (counter %d -> %d)", notifyBefore, got)
	}

	// Faithful evidence that this was a coalescable pair: the move really
	// changed the state (so both events were published for one transition) and
	// still produced exactly one notification.
	assertMoveProbe(t, probe, 1, 1)
	moved, err := svc.GetTask(ctx, a6ResourceTaskID)
	if err != nil {
		t.Fatalf("read moved task: %v", err)
	}
	if moved.State != v1.TaskStateCompleted {
		t.Fatalf("moved task state = %q, want %q (the move must change state)", moved.State, v1.TaskStateCompleted)
	}
}

// moveProbe counts the task events the move published, proving the coalescable
// pair really fired.
type moveProbe struct {
	mu           sync.Mutex
	stateChanged int
	moved        int
}

func subscribeMoveProbe(t *testing.T, eventBus bus.EventBus) *moveProbe {
	t.Helper()
	probe := &moveProbe{}
	for eventType, increment := range map[string]func(){
		events.TaskStateChanged: func() { probe.stateChanged++ },
		events.TaskMoved:        func() { probe.moved++ },
	} {
		handler := func(_ context.Context, event *bus.Event) error {
			data, ok := event.Data.(map[string]interface{})
			if !ok || data["task_id"] != a6ResourceTaskID {
				return nil
			}
			probe.mu.Lock()
			increment()
			probe.mu.Unlock()
			return nil
		}
		if _, err := eventBus.Subscribe(eventType, handler); err != nil {
			t.Fatalf("subscribe %s: %v", eventType, err)
		}
	}
	return probe
}

func assertMoveProbe(t *testing.T, probe *moveProbe, wantStateChanged, wantMoved int) {
	t.Helper()
	probe.mu.Lock()
	defer probe.mu.Unlock()
	if probe.stateChanged != wantStateChanged || probe.moved != wantMoved {
		t.Fatalf("move events = (state_changed %d, moved %d), want (%d, %d)",
			probe.stateChanged, probe.moved, wantStateChanged, wantMoved)
	}
}

// awaitA6Counter waits boundedly for the asynchronous broker worker to publish
// its outcome, so the assertion does not race the delivery.
func awaitA6Counter(t *testing.T, name, key string, wantAtLeast int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if a6Counter(t, name, key) >= wantAtLeast {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("counter %s{%s} never reached %d (currently %d)",
		name, key, wantAtLeast, a6Counter(t, name, key))
}

// newResourceAcceptanceServer starts a real MCP transport whose read/subscribe
// authorization always allows, so the test only exercises the delivery path.
func newResourceAcceptanceServer(t *testing.T, log *logger.Logger) (*mcpserver.Server, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	srv := mcpserver.NewWithProfile(
		nil, "a6-session", "a6-task", 0, log, "", false,
		mcpprofile.Legacy(mcpserver.ModeTask, false, nil),
		mcpserver.WithResourceAuthorizer(allowAllResourceAuthorizer{}),
	)
	router := gin.New()
	srv.RegisterRoutes(router)
	server := httptest.NewServer(router)
	t.Cleanup(func() {
		server.Close()
		_ = srv.Close(context.Background())
	})
	return srv, server.URL
}

type allowAllResourceAuthorizer struct{}

func (allowAllResourceAuthorizer) AuthorizeSubscribe(context.Context, string) error { return nil }

func initializeResourceSession(t *testing.T, baseURL string) string {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18",` +
		`"capabilities":{},"clientInfo":{"name":"a6","version":"1"}}}`
	response, header := postResourceRPC(t, baseURL+"/mcp", body, "")
	if !strings.Contains(response, "result") {
		t.Fatalf("initialize failed: %s", response)
	}
	if header == "" {
		t.Fatal("initialize did not mint a session")
	}
	return header
}

func subscribeResource(t *testing.T, baseURL, sessionID, uri string) {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":2,"method":"resources/subscribe","params":{"uri":"` + uri + `"}}`
	response, _ := postResourceRPC(t, baseURL+"/mcp", body, sessionID)
	if !strings.Contains(response, `"result"`) {
		t.Fatalf("subscribe failed: %s", response)
	}
}

// fillSessionChannel saturates the transport's real 100-slot notification
// channel, modelling a subscriber that never reads its stream.
func fillSessionChannel(t *testing.T, srv *mcpserver.Server, uri string) {
	t.Helper()
	for index := 0; index < 100; index++ {
		delivered, dropped := srv.NotifyResource(uri)
		if delivered != 1 || dropped != 0 {
			t.Fatalf("fill %d: delivered=%d dropped=%d, want 1/0", index, delivered, dropped)
		}
	}
}

func postResourceRPC(t *testing.T, url, body, sessionID string) (string, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, url, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if sessionID != "" {
		request.Header.Set("Mcp-Session-Id", sessionID)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("post %s: %v", url, err)
	}
	defer func() { _ = response.Body.Close() }()
	buffer := new(bytes.Buffer)
	_, _ = buffer.ReadFrom(response.Body)
	payload := buffer.String()
	// Streamable HTTP may frame the body as SSE.
	for _, line := range strings.Split(payload, "\n") {
		if strings.HasPrefix(line, "data:") {
			payload = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			break
		}
	}
	return payload, response.Header.Get("Mcp-Session-Id")
}

// a6Counter reads one labelled value of a process-wide expvar counter.
func a6Counter(t *testing.T, name, key string) int64 {
	t.Helper()
	counter, ok := expvar.Get(name).(*expvar.Map)
	if !ok {
		t.Fatalf("counter %s not registered", name)
	}
	var value int64
	counter.Do(func(entry expvar.KeyValue) {
		if entry.Key != key {
			return
		}
		parsed, err := strconv.ParseInt(entry.Value.String(), 10, 64)
		if err == nil {
			value = parsed
		}
	})
	return value
}
