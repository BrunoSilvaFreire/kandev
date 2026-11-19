package mcp

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	mcpprofile "github.com/kandev/kandev/internal/mcp/profile"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Task-state resources are scoped to the approved surfaces: a kanban task
// session and the external endpoint. Office, Automation, configuration, and
// managed-conversation profiles are outside the plan's scope, so they must
// neither advertise the capability nor answer any resources/* method.

type resourceSurfaceCase struct {
	name    string
	profile mcpprofile.Context
	allowed bool
}

func resourceSurfaceCases() []resourceSurfaceCase {
	return []resourceSurfaceCase{
		{name: "kanban task", profile: mcpprofile.Legacy(ModeTask, false, nil), allowed: true},
		{name: "external", profile: mcpprofile.Legacy(ModeExternal, false, nil), allowed: true},
		{name: "configuration", profile: mcpprofile.Legacy(ModeConfig, false, nil)},
		{name: "office", profile: mcpprofile.Legacy(ModeOffice, false, nil)},
		{name: "automation", profile: mcpprofile.Legacy(ModeAutomation, false, nil)},
		{name: "managed conversation", profile: mcpprofile.New(mcpprofile.SurfaceManagedConversation, nil, nil)},
	}
}

func TestResourcesScopedToApprovedSurfaces(t *testing.T) {
	for _, testCase := range resourceSurfaceCases() {
		t.Run(testCase.name, func(t *testing.T) {
			_, ts := newResourceServerForProfile(t, testCase.profile)
			sessionID, initializeBody := initializeResourceSession(t, ts)

			var initialized struct {
				Result struct {
					Capabilities map[string]json.RawMessage `json:"capabilities"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal([]byte(extractDataLine(initializeBody)), &initialized))
			_, advertised := initialized.Result.Capabilities["resources"]
			assert.Equal(t, testCase.allowed, advertised,
				"resources capability advertisement must match the surface scope")

			list := postJSONRPC(t, ts.URL+"/mcp", `{"jsonrpc":"2.0","id":2,"method":"resources/list","params":{}}`, sessionID)
			templates := postJSONRPC(t, ts.URL+"/mcp",
				`{"jsonrpc":"2.0","id":3,"method":"resources/templates/list","params":{}}`, sessionID)
			subscribe := postJSONRPC(t, ts.URL+"/mcp",
				`{"jsonrpc":"2.0","id":4,"method":"resources/subscribe","params":{"uri":"tasks://`+acceptanceOwnTaskID+`"}}`, sessionID)
			read := postJSONRPC(t, ts.URL+"/mcp",
				`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"tasks://`+acceptanceOwnTaskID+`"}}`, sessionID)

			if testCase.allowed {
				assert.Empty(t, jsonField(t, extractDataLine(list.body), "error"), list.body)
				assert.Empty(t, jsonField(t, extractDataLine(templates.body), "error"), templates.body)
				assert.Empty(t, jsonField(t, extractDataLine(subscribe.body), "error"), subscribe.body)
				assert.Empty(t, jsonField(t, extractDataLine(read.body), "error"), read.body)
				return
			}
			for _, response := range []string{list.body, templates.body, subscribe.body, read.body} {
				assertResourceRefusal(t, response, mcp.METHOD_NOT_FOUND, "resources not supported")
			}
		})
	}
}

// TestResourcesStopServingAfterSurfaceChange covers the runtime transition: a
// task session that switches to a configuration profile must stop serving and
// delivering task state even though the capability was declared at
// construction (mcp-go has no runtime capability removal).
func TestResourcesStopServingAfterSurfaceChange(t *testing.T) {
	srv, ts := newResourceServerForProfile(t, mcpprofile.Legacy(ModeTask, false, nil))
	sessionID, _ := initializeResourceSession(t, ts)

	before := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":2,"method":"resources/subscribe","params":{"uri":"tasks://`+acceptanceOwnTaskID+`"}}`, sessionID)
	assert.Empty(t, jsonField(t, extractDataLine(before.body), "error"), before.body)

	srv.SetMode(ModeConfig)

	after := postJSONRPC(t, ts.URL+"/mcp",
		`{"jsonrpc":"2.0","id":3,"method":"resources/subscribe","params":{"uri":"tasks://`+acceptanceOwnTaskID+`"}}`, sessionID)
	assertResourceRefusal(t, after.body, mcp.METHOD_NOT_FOUND, "resources not supported")

	delivered, dropped := srv.NotifyResource("tasks://" + acceptanceOwnTaskID)
	assert.Zero(t, delivered, "a configuration profile must not deliver task state")
	assert.Zero(t, dropped)
}

func newResourceServerForProfile(t *testing.T, profile mcpprofile.Context) (*Server, *httptest.Server) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	srv := NewWithProfile(newFakeResourceBackend(), "", "", 10005, newTestLogger(t), "", false, profile,
		WithResourceAuthorizer(allowAllTestAuthorizer{}))
	router := gin.New()
	srv.RegisterRoutes(router)
	ts := httptest.NewServer(router)
	t.Cleanup(func() {
		ts.Close()
		_ = srv.Close(context.Background())
	})
	return srv, ts
}

type allowAllTestAuthorizer struct{}

func (allowAllTestAuthorizer) AuthorizeSubscribe(context.Context, string) error { return nil }
