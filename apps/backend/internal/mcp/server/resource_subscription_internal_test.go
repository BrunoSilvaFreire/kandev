package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Unit tests for the subscription registry and the transport interceptor, plus
// the SSE-transport refusal/delivery framing. The protocol acceptance examples
// live in resource_subscription_acceptance_test.go.

func TestSubscriptionRegistryLifecycle(t *testing.T) {
	registry := newSubscriptionRegistry()
	registry.subscribe("session-1", "tasks://a")
	registry.subscribe("session-1", "tasks://b")
	registry.subscribe("session-2", "tasks://a")

	assert.ElementsMatch(t, []string{"session-1", "session-2"}, registry.sessionsForURI("tasks://a"))
	assert.Equal(t, []string{"session-1"}, registry.sessionsForURI("tasks://b"))

	registry.unsubscribe("session-1", "tasks://a")
	assert.Equal(t, []string{"session-2"}, registry.sessionsForURI("tasks://a"))

	// Unsubscribing twice is a no-op, matching the MCP specification.
	registry.unsubscribe("session-1", "tasks://a")
	registry.unsubscribe("unknown", "tasks://a")

	registry.clearSession("session-2")
	assert.Empty(t, registry.sessionsForURI("tasks://a"))

	// Empty identities are ignored rather than creating a phantom recipient.
	registry.subscribe("", "tasks://c")
	registry.subscribe("session-3", "")
	assert.Empty(t, registry.sessionsForURI("tasks://c"))
}

func TestInterceptorDelegatesOtherRequestsByteIdentically(t *testing.T) {
	srv := New(newFakeResourceBackend(), "s", "t", 10005, newTestLogger(t), "", false, ModeTask)
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	body := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	var received []byte
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var err error
		received, err = io.ReadAll(r.Body)
		require.NoError(t, err)
	})

	request := httptest.NewRequest(http.MethodPost, "http://localhost/mcp", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	srv.interceptStreamableHTTP(next).ServeHTTP(httptest.NewRecorder(), request)
	assert.Equal(t, body, received)

	// A GET has no body to inspect and must pass through untouched.
	getCalls := 0
	getNext := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { getCalls++ })
	getRequest := httptest.NewRequest(http.MethodGet, "http://localhost/mcp", nil)
	srv.interceptStreamableHTTP(getNext).ServeHTTP(httptest.NewRecorder(), getRequest)
	assert.Equal(t, 1, getCalls)
}

func TestInterceptorRefusalEchoesRequestID(t *testing.T) {
	srv := New(newFakeResourceBackend(), "s", "t", 10005, newTestLogger(t), "", false, ModeTask)
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	body := `{"jsonrpc":"2.0","id":"request-7","method":"resources/subscribe","params":{"uri":"nonsense://x"}}`
	request := httptest.NewRequest(http.MethodPost, "http://localhost/mcp", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	srv.interceptStreamableHTTP(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("a refused request must not reach the transport")
	})).ServeHTTP(recorder, request)

	var response struct {
		ID    any `json:"id"`
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, "request-7", response.ID)
	assert.Equal(t, mcp.INVALID_PARAMS, response.Error.Code)
}

// TestSSETransportRefusalAndDelivery covers the second transport's framing: the
// SSE client has already been handed a 202 for its POST, so a refusal must
// arrive as a JSON-RPC error frame and a notification as a URI-only update.
func TestSSETransportRefusalAndDelivery(t *testing.T) {
	srv, ts := newSSEResourceTestServer(t, newFakeResourceBackend())
	uri := "tasks://" + acceptanceOwnTaskID

	response, err := http.Get(ts.URL + "/sse")
	require.NoError(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })
	reader := bufio.NewReader(response.Body)
	endpointURL := readSSEEndpoint(t, ts.URL, reader)

	// The transport only delivers server-initiated messages to an initialized
	// session, so complete the legacy handshake first.
	postSSEMessage(t, endpointURL, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":`+
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"sse-client","version":"1"}}}`)
	initialized := readSSEMessage(t, reader)
	assert.Contains(t, initialized, "result", "initialize ack = %v", initialized)

	postSSEMessage(t, endpointURL, `{"jsonrpc":"2.0","id":1,"method":"resources/subscribe","params":{"uri":"nonsense://not-a-resource"}}`)
	refusal := readSSEMessage(t, reader)
	errorPayload, ok := refusal["error"].(map[string]any)
	require.True(t, ok, "refusal frame = %v", refusal)
	assert.Equal(t, float64(mcp.INVALID_PARAMS), errorPayload["code"])
	assert.Equal(t, "uri must match tasks://{task_id} or tasks://board", errorPayload["message"])

	postSSEMessage(t, endpointURL, `{"jsonrpc":"2.0","id":2,"method":"resources/subscribe","params":{"uri":"`+uri+`"}}`)
	ack := readSSEMessage(t, reader)
	assert.Contains(t, ack, "result", "subscribe ack = %v", ack)

	srv.NotifyResource(uri)
	notification := readSSEMessage(t, reader)
	assert.Equal(t, resourceUpdatedMethod, notification["method"])
	params, _ := notification["params"].(map[string]any)
	assert.Equal(t, uri, params["uri"])
}

// TestModernRequestUsesInvalidParamsForUnavailableResource pins the era choice:
// 2026-07-28 aligned an unavailable resource with JSON-RPC InvalidParams, while
// legacy revisions keep the MCP-specific -32002.
func TestModernRequestUsesInvalidParamsForUnavailableResource(t *testing.T) {
	srv := New(newFakeResourceBackend(), "s", "t", 10005, newTestLogger(t), "", false, ModeTask)
	t.Cleanup(func() { _ = srv.Close(context.Background()) })

	body := `{"jsonrpc":"2.0","id":1,"method":"resources/subscribe","params":{"uri":"tasks://` +
		acceptanceForeignTaskID + `","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28"}}}`
	request := httptest.NewRequest(http.MethodPost, "http://localhost/mcp", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	recorder := httptest.NewRecorder()
	srv.interceptStreamableHTTP(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("a refused request must not reach the transport")
	})).ServeHTTP(recorder, request)

	assertResourceRefusal(t, recorder.Body.String(), mcp.INVALID_PARAMS,
		"task resource is not visible to this caller")
}

// TestBackendRoutesApplyResourceRefusal pins the second route registration: the
// backend's external /mcp group must wrap the transport the same way agentctl
// does.
func TestBackendRoutesApplyResourceRefusal(t *testing.T) {
	srv := NewExternal(newFakeResourceBackend(), newTestLogger(t), "")
	gin.SetMode(gin.TestMode)
	router := gin.New()
	srv.RegisterBackendRoutes(router)
	ts := httptest.NewServer(router)
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Close(context.Background())
	})

	initialized := postJSONRPC(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":`+
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"external","version":"1"}}}`, "")
	require.Equal(t, http.StatusOK, initialized.statusCode, initialized.body)

	refused := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":2,"method":"resources/subscribe","params":{"uri":"nonsense://not-a-resource"}}`,
		initialized.sessionID)
	assertResourceRefusal(t, refused.body, mcp.INVALID_PARAMS,
		"uri must match tasks://{task_id} or tasks://board")
}

func newSSEResourceTestServer(t *testing.T, backend BackendClient) (*Server, *httptest.Server) {
	t.Helper()
	listener := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	port := listener.Listener.Addr().(*net.TCPAddr).Port
	baseURL := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port))

	srv := NewWithProfile(backend, "sse-session", "sse-task", port, newTestLogger(t), "", false,
		mcpprofile.Legacy(ModeTask, false, nil), WithSSEBaseURL(baseURL))
	gin.SetMode(gin.TestMode)
	router := gin.New()
	srv.RegisterRoutes(router)
	listener.Config.Handler = router
	listener.Start()
	t.Cleanup(func() {
		listener.Close()
		_ = srv.Close(context.Background())
	})
	return srv, listener
}

func readSSEEndpoint(t *testing.T, baseURL string, reader *bufio.Reader) string {
	t.Helper()
	for {
		line, err := reader.ReadString('\n')
		require.NoError(t, err)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		endpoint, err := url.Parse(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		require.NoError(t, err)
		if !endpoint.IsAbs() {
			base, baseErr := url.Parse(baseURL)
			require.NoError(t, baseErr)
			endpoint = base.ResolveReference(endpoint)
		}
		return endpoint.String()
	}
}

func postSSEMessage(t *testing.T, endpointURL, body string) {
	t.Helper()
	response, err := http.Post(endpointURL, "application/json", strings.NewReader(body))
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	assert.Equal(t, http.StatusAccepted, response.StatusCode)
}

func readSSEMessage(t *testing.T, reader *bufio.Reader) map[string]any {
	t.Helper()
	type result struct {
		message map[string]any
		err     error
	}
	frames := make(chan result, 1)
	go func() {
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				frames <- result{err: err}
				return
			}
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var message map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &message); err != nil {
				frames <- result{err: err}
				return
			}
			frames <- result{message: message}
			return
		}
	}()
	select {
	case frame := <-frames:
		require.NoError(t, frame.err)
		return frame.message
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for an SSE message")
		return nil
	}
}
