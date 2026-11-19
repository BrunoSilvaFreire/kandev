package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"expvar"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	ws "github.com/kandev/kandev/pkg/websocket"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Acceptance tests for the MCP task-state resources feature
// (docs/specs/tasks/system-design/mcp-task-state-resources.md). Each test is
// named by its acceptance example ID and drives the real transport through the
// registered gin routes, so the subscription interceptor is exercised exactly
// as a client would reach it.
//
// The event broker's trigger side (which event becomes which notification) is
// covered by internal/mcp/resourcebroker; these tests own the protocol surface.

const (
	acceptanceOwnTaskID     = "8d9f85f8-1ce0-49e8-bdc5-b607818f8552"
	acceptanceForeignTaskID = "11111111-2222-3333-4444-555555555555"
	acceptanceOwnTaskHealth = `{"task_id":"` + acceptanceOwnTaskID + `","state":"IN_PROGRESS",` +
		`"current_step_id":"f7e3e858-6ccd-4a50-8270-4401bcbb9f39","current_step":"Architect",` +
		`"gate":{"blocked":true,"revision":0,"blockers":[]},"pending_question_count":0,"pending_questions":[]}`
)

func TestAcceptanceA1ResourceCapabilityDeclaredAndToolsIntact(t *testing.T) {
	_, ts := newResourceAcceptanceServer(t, newFakeResourceBackend())

	response := postJSONRPC(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":`+
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"claude-code","version":"1.0"}}}`, "")
	require.Equal(t, http.StatusOK, response.statusCode, response.body)
	require.NotEmpty(t, response.sessionID)

	var message struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
			Capabilities    struct {
				Tools struct {
					ListChanged bool `json:"listChanged"`
				} `json:"tools"`
				Resources struct {
					ListChanged bool `json:"listChanged"`
					Subscribe   bool `json:"subscribe"`
				} `json:"resources"`
			} `json:"capabilities"`
			ServerInfo struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(extractDataLine(response.body)), &message))
	assert.Equal(t, "2025-06-18", message.Result.ProtocolVersion)
	assert.True(t, message.Result.Capabilities.Tools.ListChanged)
	assert.True(t, message.Result.Capabilities.Resources.ListChanged, "resources.listChanged must be declared")
	assert.True(t, message.Result.Capabilities.Resources.Subscribe, "resources.subscribe must be declared")
	assert.Equal(t, "kandev-mcp", message.Result.ServerInfo.Name)
}

func TestAcceptanceA2ResourceListAndTemplatesExposeTaskResources(t *testing.T) {
	_, ts := newResourceAcceptanceServer(t, newFakeResourceBackend())
	sessionID, _ := initializeResourceSession(t, ts)

	templates := postJSONRPC(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":2,"method":"resources/templates/list","params":{}}`, sessionID)
	require.Equal(t, http.StatusOK, templates.statusCode, templates.body)
	var templateMessage struct {
		Result struct {
			ResourceTemplates []struct {
				URITemplate string `json:"uriTemplate"`
				Name        string `json:"name"`
				MIMEType    string `json:"mimeType"`
			} `json:"resourceTemplates"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(extractDataLine(templates.body)), &templateMessage))
	require.Len(t, templateMessage.Result.ResourceTemplates, 1)
	assert.Equal(t, "tasks://{task_id}", templateMessage.Result.ResourceTemplates[0].URITemplate)
	assert.Equal(t, "application/json", templateMessage.Result.ResourceTemplates[0].MIMEType)

	list := postJSONRPC(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":3,"method":"resources/list","params":{}}`, sessionID)
	require.Equal(t, http.StatusOK, list.statusCode, list.body)
	var listMessage struct {
		Result struct {
			Resources []struct {
				URI         string `json:"uri"`
				Name        string `json:"name"`
				Description string `json:"description"`
				MIMEType    string `json:"mimeType"`
			} `json:"resources"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(extractDataLine(list.body)), &listMessage))
	require.Len(t, listMessage.Result.Resources, 1)
	assert.Equal(t, "tasks://board", listMessage.Result.Resources[0].URI)
	assert.Equal(t, "application/json", listMessage.Result.Resources[0].MIMEType)
	assert.NotEmpty(t, listMessage.Result.Resources[0].Description)
}

func TestAcceptanceA3ResourceReadAllowedAndDenied(t *testing.T) {
	_, ts := newResourceAcceptanceServer(t, newFakeResourceBackend())
	sessionID, _ := initializeResourceSession(t, ts)

	allowed := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":4,"method":"resources/read","params":{"uri":"tasks://`+acceptanceOwnTaskID+`"}}`, sessionID)
	require.Equal(t, http.StatusOK, allowed.statusCode, allowed.body)
	var readMessage struct {
		Result struct {
			Contents []struct {
				URI      string `json:"uri"`
				MIMEType string `json:"mimeType"`
				Text     string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(extractDataLine(allowed.body)), &readMessage))
	require.Len(t, readMessage.Result.Contents, 1)
	contents := readMessage.Result.Contents[0]
	assert.Equal(t, "tasks://"+acceptanceOwnTaskID, contents.URI)
	assert.Equal(t, "application/json", contents.MIMEType)
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(contents.Text), &payload))
	assert.Equal(t, acceptanceOwnTaskID, payload["task_id"])
	assert.Equal(t, "IN_PROGRESS", payload["state"])
	assert.Equal(t, "Architect", payload["current_step"])

	denied := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"tasks://`+acceptanceForeignTaskID+`"}}`, sessionID)
	require.Equal(t, http.StatusOK, denied.statusCode, denied.body)
	assertResourceRefusal(t, denied.body, mcp.RESOURCE_NOT_FOUND, "task resource is not visible to this caller")

	// A task that does not exist must be indistinguishable from one the caller
	// may not see.
	miss := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":6,"method":"resources/read","params":{"uri":"tasks://00000000-0000-0000-0000-000000000000"}}`, sessionID)
	require.Equal(t, http.StatusOK, miss.statusCode, miss.body)
	assertResourceRefusal(t, miss.body, mcp.RESOURCE_NOT_FOUND, "task resource is not visible to this caller")
	assert.Equal(t, reframeErrorBody(t, denied.body), reframeErrorBody(t, miss.body),
		"a denial and a miss must not be distinguishable")
}

func TestAcceptanceA4SubscribeNotifyUnsubscribe(t *testing.T) {
	srv, ts := newResourceAcceptanceServer(t, newFakeResourceBackend())
	sessionID, _ := initializeResourceSession(t, ts)
	frames, _ := streamResourceNotifications(t, ts, sessionID)
	uri := "tasks://" + acceptanceOwnTaskID

	subscribed := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":6,"method":"resources/subscribe","params":{"uri":"`+uri+`"}}`, sessionID)
	require.Equal(t, http.StatusOK, subscribed.statusCode, subscribed.body)
	assert.Empty(t, jsonField(t, extractDataLine(subscribed.body), "error"), "subscribe must be acknowledged")

	srv.NotifyResource(uri)
	notification := awaitResourceNotification(t, frames)
	assert.Equal(t, "notifications/resources/updated", notification.Method)
	assert.Equal(t, uri, notification.URI)

	unsubscribed := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":7,"method":"resources/unsubscribe","params":{"uri":"`+uri+`"}}`, sessionID)
	require.Equal(t, http.StatusOK, unsubscribed.statusCode, unsubscribed.body)
	assert.Empty(t, jsonField(t, extractDataLine(unsubscribed.body), "error"), "unsubscribe must be acknowledged")

	srv.NotifyResource(uri)
	assertNoResourceNotification(t, frames, 300*time.Millisecond)
}

func TestAcceptanceA5SubscribeRefusalNamesRule(t *testing.T) {
	srv, ts := newResourceAcceptanceServer(t, newFakeResourceBackend())
	sessionID, _ := initializeResourceSession(t, ts)

	malformedBefore := resourceDenialCount(t, denialRuleMalformedURI)
	malformed := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":8,"method":"resources/subscribe","params":{"uri":"nonsense://not-a-resource"}}`, sessionID)
	assertResourceRefusal(t, malformed.body, mcp.INVALID_PARAMS, "uri must match tasks://{task_id} or tasks://board")
	assert.Greater(t, resourceDenialCount(t, denialRuleMalformedURI), malformedBefore)

	foreignBefore := resourceDenialCount(t, denialRuleNotVisible)
	foreign := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":9,"method":"resources/subscribe","params":{"uri":"tasks://`+acceptanceForeignTaskID+`"}}`, sessionID)
	assertResourceRefusal(t, foreign.body, mcp.RESOURCE_NOT_FOUND, "task resource is not visible to this caller")
	assert.Greater(t, resourceDenialCount(t, denialRuleNotVisible), foreignBefore)

	// A refusal must not create a subscription in the delivery registry.
	assert.Empty(t, srv.subscriptions.sessionsForURI("tasks://"+acceptanceForeignTaskID))
	assert.Empty(t, srv.subscriptions.sessionsForURI("nonsense://not-a-resource"))
}

// sessionNotificationCapacity is mcp-go's per-session notification channel size
// (server/session.go). A subscriber that never reads its stream stops at this
// bound instead of growing memory.
const sessionNotificationCapacity = 100

func TestAcceptanceA6BoundedDeliveryNeverBlocks(t *testing.T) {
	srv, _ := newResourceAcceptanceServer(t, newFakeResourceBackend())
	session := &undrainedClientSession{id: "undrained-session",
		channel: make(chan mcp.JSONRPCNotification, sessionNotificationCapacity)}
	require.NoError(t, srv.mcpServer.RegisterSession(context.Background(), session))
	uri := "tasks://" + acceptanceOwnTaskID
	srv.subscriptions.subscribe(session.id, uri)

	// Fill the real 100-slot channel: an undrained subscriber.
	for i := 0; i < sessionNotificationCapacity; i++ {
		delivered, dropped := srv.NotifyResource(uri)
		require.Equal(t, 1, delivered, "send %d must be accepted", i)
		require.Zero(t, dropped, "send %d must be accepted", i)
	}

	start := time.Now()
	delivered, dropped := srv.NotifyResource(uri)
	elapsed := time.Since(start)
	assert.Zero(t, delivered, "a full channel must not accept more")
	assert.Equal(t, 1, dropped, "the dropped send must be reported")
	assert.Less(t, elapsed, 200*time.Millisecond, "an undrained subscriber must not block delivery")
}

func TestAcceptanceA7ToolsOnlyClientUnchanged(t *testing.T) {
	srv, ts := newResourceAcceptanceServer(t, newFakeResourceBackend())
	sessionID, _ := initializeResourceSession(t, ts)

	list := postJSONRPC(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":10,"method":"tools/list","params":{}}`, sessionID)
	require.Equal(t, http.StatusOK, list.statusCode, list.body)
	var listMessage struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(extractDataLine(list.body)), &listMessage))
	assert.Len(t, listMessage.Result.Tools, len(srv.mcpServer.ListTools()),
		"enabling resources must not change the tool surface")
	require.NotEmpty(t, listMessage.Result.Tools)

	call := postJSONRPC(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":`+
		`{"name":"get_task_health_kandev","arguments":{"task_id":"`+acceptanceOwnTaskID+`"}}}`, sessionID)
	require.Equal(t, http.StatusOK, call.statusCode, call.body)
	var callMessage struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(extractDataLine(call.body)), &callMessage))
	require.NotEmpty(t, callMessage.Result.Content)
	assert.Contains(t, callMessage.Result.Content[0].Text, acceptanceOwnTaskID)
}

// TestAcceptanceA3BoardResourceListsVisibleTasks covers the concrete board
// resource half of A2/A3: reading it returns the caller's visible tasks,
// reduced to the board projection.
func TestAcceptanceA3BoardResourceListsVisibleTasks(t *testing.T) {
	_, ts := newResourceAcceptanceServer(t, newFakeResourceBackend())
	sessionID, _ := initializeResourceSession(t, ts)

	read := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":12,"method":"resources/read","params":{"uri":"tasks://board"}}`, sessionID)
	require.Equal(t, http.StatusOK, read.statusCode, read.body)
	var message struct {
		Result struct {
			Contents []struct {
				Text string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal([]byte(extractDataLine(read.body)), &message))
	require.Len(t, message.Result.Contents, 1)
	var board struct {
		Tasks []struct {
			TaskID string `json:"task_id"`
			Title  string `json:"title"`
			State  string `json:"state"`
		} `json:"tasks"`
	}
	require.NoError(t, json.Unmarshal([]byte(message.Result.Contents[0].Text), &board))
	require.Len(t, board.Tasks, 1)
	assert.Equal(t, acceptanceOwnTaskID, board.Tasks[0].TaskID)
	assert.Equal(t, "Acceptance task", board.Tasks[0].Title)
	assert.Equal(t, "IN_PROGRESS", board.Tasks[0].State)
}

// --- harness ---------------------------------------------------------------

// fakeResourceBackend answers the small set of backend actions the resource
// surface uses. The foreign task is simply absent, which is exactly how the
// real task service reports a task the caller cannot see.
type fakeResourceBackend struct {
	mu sync.Mutex
}

func newFakeResourceBackend() *fakeResourceBackend { return &fakeResourceBackend{} }

func (f *fakeResourceBackend) RequestPayload(_ context.Context, action string, payload, result interface{}) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch action {
	case ws.ActionMCPGetTaskHealth:
		if payloadString(payload, "task_id") != acceptanceOwnTaskID {
			return &BackendError{Code: ws.ErrorCodeNotFound, Message: "task not found"}
		}
		return decodeFakePayload(acceptanceOwnTaskHealth, result)
	case ws.ActionMCPResourceAuthorizeSubscribe:
		if payloadString(payload, "uri") == "tasks://board" {
			return nil
		}
		if payloadString(payload, "uri") != "tasks://"+acceptanceOwnTaskID {
			return &BackendError{Code: ws.ErrorCodeNotFound, Message: "task not found"}
		}
		return nil
	case ws.ActionMCPListWorkspaces:
		return decodeFakePayload(`{"workspaces":[{"id":"ws-1"}],"total":1}`, result)
	case ws.ActionMCPListWorkflows:
		return decodeFakePayload(`{"workflows":[{"id":"wf-1"}],"total":1}`, result)
	case ws.ActionMCPListTasks:
		return decodeFakePayload(`{"tasks":[{"id":"`+acceptanceOwnTaskID+`","title":"Acceptance task","state":"IN_PROGRESS"}],"total":1}`, result)
	default:
		return fmt.Errorf("unexpected backend action %q", action)
	}
}

func decodeFakePayload(raw string, result interface{}) error {
	if result == nil {
		return nil
	}
	return json.Unmarshal([]byte(raw), result)
}

func payloadString(payload interface{}, key string) string {
	switch typed := payload.(type) {
	case map[string]string:
		return typed[key]
	case map[string]interface{}:
		value, _ := typed[key].(string)
		return value
	default:
		return ""
	}
}

// undrainedClientSession never reads its notification channel, modelling a dead
// peer.
type undrainedClientSession struct {
	id      string
	channel chan mcp.JSONRPCNotification
}

func (s *undrainedClientSession) Initialize()       {}
func (s *undrainedClientSession) Initialized() bool { return true }
func (s *undrainedClientSession) SessionID() string { return s.id }
func (s *undrainedClientSession) NotificationChannel() chan<- mcp.JSONRPCNotification {
	return s.channel
}

func newResourceAcceptanceServer(t *testing.T, backend BackendClient) (*Server, *httptest.Server) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	srv := New(backend, "resource-session", "resource-task", 10005, newTestLogger(t), "", false, ModeTask)
	router := gin.New()
	srv.RegisterRoutes(router)
	ts := httptest.NewServer(router)
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Close(context.Background())
	})
	return srv, ts
}

func initializeResourceSession(t *testing.T, ts *httptest.Server) (string, string) {
	t.Helper()
	response := postJSONRPC(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":`+
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"acceptance","version":"1"}}}`, "")
	require.Equal(t, http.StatusOK, response.statusCode, response.body)
	require.NotEmpty(t, response.sessionID)
	return response.sessionID, response.body
}

type resourceNotification struct {
	Method string
	URI    string
}

// streamResourceNotifications opens the standalone GET stream a legacy client
// uses to receive server-initiated messages.
func streamResourceNotifications(t *testing.T, ts *httptest.Server, sessionID string) (<-chan resourceNotification, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/mcp", nil)
	require.NoError(t, err)
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Mcp-Session-Id", sessionID)
	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, response.StatusCode)

	frames := make(chan resourceNotification, 8)
	go func() {
		defer close(frames)
		reader := bufio.NewReader(response.Body)
		for {
			line, readErr := reader.ReadString('\n')
			if readErr != nil {
				return
			}
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var frame struct {
				Method string `json:"method"`
				Params struct {
					URI string `json:"uri"`
				} `json:"params"`
			}
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &frame) != nil {
				continue
			}
			if frame.Method != resourceUpdatedMethod {
				continue
			}
			select {
			case frames <- resourceNotification{Method: frame.Method, URI: frame.Params.URI}:
			case <-ctx.Done():
				return
			}
		}
	}()
	cleanup := func() {
		cancel()
		_ = response.Body.Close()
	}
	// Registered after the server's own cleanup, so LIFO order closes the
	// stream before httptest.Server.Close waits for it.
	t.Cleanup(cleanup)
	return frames, cleanup
}

func awaitResourceNotification(t *testing.T, frames <-chan resourceNotification) resourceNotification {
	t.Helper()
	select {
	case notification, ok := <-frames:
		require.True(t, ok, "notification stream closed")
		return notification
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for notifications/resources/updated")
		return resourceNotification{}
	}
}

func assertNoResourceNotification(t *testing.T, frames <-chan resourceNotification, window time.Duration) {
	t.Helper()
	select {
	case notification, ok := <-frames:
		if ok {
			t.Fatalf("unexpected notification after unsubscribe: %+v", notification)
		}
	case <-time.After(window):
	}
}

func assertResourceRefusal(t *testing.T, body string, code int, message string) {
	t.Helper()
	var response struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal([]byte(extractDataLine(body)), &response), "body = %q", body)
	assert.Equal(t, code, response.Error.Code, "body = %q", body)
	assert.Equal(t, message, response.Error.Message)
}

// reframeErrorBody drops nothing but the echoed request id, which necessarily
// differs between the two requests.
func reframeErrorBody(t *testing.T, body string) map[string]any {
	t.Helper()
	var message map[string]any
	require.NoError(t, json.Unmarshal([]byte(extractDataLine(body)), &message), "body = %q", body)
	delete(message, "id")
	return message
}

func jsonField(t *testing.T, body, field string) any {
	t.Helper()
	var message map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &message), "body = %q", body)
	return message[field]
}

// resourceDenialCount reads one label of the process-wide refusal counter.
func resourceDenialCount(t *testing.T, rule string) int64 {
	t.Helper()
	value, _ := expvarInt(resourceSubscribeDeniedTotal, "rule="+rule)
	return value
}

// expvarInt reads one labelled counter value from a process-wide expvar map.
func expvarInt(counter *expvar.Map, key string) (int64, bool) {
	var value int64
	var found bool
	counter.Do(func(entry expvar.KeyValue) {
		if entry.Key != key {
			return
		}
		parsed, err := strconv.ParseInt(entry.Value.String(), 10, 64)
		if err != nil {
			return
		}
		value, found = parsed, true
	})
	return value, found
}
