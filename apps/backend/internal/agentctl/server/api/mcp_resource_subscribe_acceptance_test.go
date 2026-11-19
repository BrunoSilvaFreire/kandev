package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/kandev/kandev/internal/agentctl/server/config"
	"github.com/kandev/kandev/internal/agentctl/server/process"
	mcpserver "github.com/kandev/kandev/internal/mcp/server"
	ws "github.com/kandev/kandev/pkg/websocket"
)

// Acceptance A8: an in-session agent subscribing to a task it cannot see is
// refused with the same named JSON-RPC error the external endpoint returns.
//
// This drives the real in-session path end to end: the agent POSTs
// resources/subscribe to agentctl's MCP endpoint, agentctl crosses its
// ChannelBackendClient and the agent stream WebSocket to the backend, the
// backend's refusal comes back as a WebSocket error, and agentctl frames it as
// the -32002 JSON-RPC refusal. The test's WebSocket peer stands in for the
// backend and replies exactly as the scoped task service does (see
// internal/mcp/handlers resource_subscribe_acceptance_test.go for the backend
// half).
const (
	a8ForeignTaskURI       = "tasks://11111111-2222-3333-4444-555555555555"
	a8NotVisibleMessage    = "task resource is not visible to this caller"
	a8AuthorizeAction      = "mcp.resource.authorize_subscribe"
	a8JSONRPCResourceError = -32002
)

func TestAcceptanceA8InSessionSubscribeRefusedOverAgentStream(t *testing.T) {
	agentctl, _ := newMCPServerWithAgentStream(t)
	server := httptest.NewServer(agentctl.router)
	t.Cleanup(server.Close)
	conn := dialTestWS(t, server)
	t.Cleanup(func() { _ = conn.Close() })

	authorizations := make(chan ws.Message, 4)
	go answerAgentStreamRequests(t, conn, authorizations)

	sessionID := a8InitializeSession(t, server.URL)
	response := a8Post(t, server.URL+"/mcp",
		`{"jsonrpc":"2.0","id":2,"method":"resources/subscribe","params":{"uri":"`+a8ForeignTaskURI+`"}}`, sessionID)

	var message struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(a8Payload(response)), &message); err != nil {
		t.Fatalf("decode refusal %q: %v", response, err)
	}
	if message.Error.Code != a8JSONRPCResourceError || message.Error.Message != a8NotVisibleMessage {
		t.Fatalf("refusal = %+v, want code %d and %q", message.Error, a8JSONRPCResourceError, a8NotVisibleMessage)
	}

	select {
	case request := <-authorizations:
		if request.Action != a8AuthorizeAction {
			t.Fatalf("agent stream action = %q, want %q", request.Action, a8AuthorizeAction)
		}
		var payload struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(request.Payload, &payload); err != nil {
			t.Fatalf("decode authorization payload: %v", err)
		}
		if payload.URI != a8ForeignTaskURI {
			t.Fatalf("authorization uri = %q, want %q", payload.URI, a8ForeignTaskURI)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("resources/subscribe never crossed the agent stream")
	}
}

// newMCPServerWithAgentStream wires the MCP server and the agent stream to one
// ChannelBackendClient, exactly as cmd/agentctl does.
func newMCPServerWithAgentStream(t *testing.T) (*Server, *mcpserver.ChannelBackendClient) {
	t.Helper()
	log := newTestLogger()
	cfg := &config.InstanceConfig{Port: 0, WorkDir: t.TempDir()}
	backend := mcpserver.NewChannelBackendClient(log)
	t.Cleanup(backend.Close)
	mcpServer := mcpserver.New(backend, "a8-session", "a8-task", 0, log, "", false, mcpserver.ModeTask)
	return NewServer(cfg, process.NewManager(cfg, log), mcpServer, backend, log), backend
}

// answerAgentStreamRequests is the backend side of the stream: it records every
// authorization request and answers with the scoped task-service refusal.
func answerAgentStreamRequests(t *testing.T, conn *websocket.Conn, authorizations chan<- ws.Message) {
	t.Helper()
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var request ws.Message
		if json.Unmarshal(data, &request) != nil || request.Type != ws.MessageTypeRequest {
			continue
		}
		select {
		case authorizations <- request:
		default:
		}
		refusal, err := ws.NewError(request.ID, request.Action, ws.ErrorCodeNotFound, a8NotVisibleMessage, nil)
		if err != nil {
			return
		}
		out, err := json.Marshal(refusal)
		if err != nil {
			return
		}
		if err := conn.WriteMessage(websocket.TextMessage, out); err != nil {
			return
		}
	}
}

func a8InitializeSession(t *testing.T, baseURL string) string {
	t.Helper()
	response := a8Post(t, baseURL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":`+
		`{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"a8","version":"1"}}}`, "")
	if !strings.Contains(a8Payload(response), `"result"`) {
		t.Fatalf("initialize failed: %s", response)
	}
	if response.sessionID == "" {
		t.Fatal("initialize did not mint a session")
	}
	return response.sessionID
}

type a8Response struct {
	body      string
	sessionID string
}

func a8Post(t *testing.T, url, body, sessionID string) a8Response {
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
	return a8Response{body: buffer.String(), sessionID: response.Header.Get("Mcp-Session-Id")}
}

// a8Payload unwraps the SSE framing streamable HTTP may use for a response.
func a8Payload(response a8Response) string {
	for _, line := range strings.Split(response.body, "\n") {
		if strings.HasPrefix(line, "data:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
	return strings.TrimSpace(response.body)
}
