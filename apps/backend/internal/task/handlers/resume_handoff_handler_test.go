package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kandev/kandev/internal/common/logger"
	"github.com/kandev/kandev/internal/orchestrator"
	"github.com/kandev/kandev/internal/task/repository/repoerrors"
	"github.com/kandev/kandev/internal/task/service"
)

type mockResumeHandoffOrchestrator struct {
	result       orchestrator.ResumeHandoffResult
	err          error
	delay        time.Duration
	sessionID    string
	instructions string
}

func (m *mockResumeHandoffOrchestrator) ResumeWithHandoff(ctx context.Context, sessionID string, req orchestrator.HandoffRequest) (orchestrator.ResumeHandoffResult, error) {
	m.sessionID = sessionID
	m.instructions = req.Instructions
	if m.delay > 0 {
		select {
		case <-time.After(m.delay):
		case <-ctx.Done():
			return orchestrator.ResumeHandoffResult{}, ctx.Err()
		}
	}
	return m.result, m.err
}

// DraftHandoff satisfies resumeHandoffOrchestrator. The shared mock returns the
// same handoff/prompt as resume, which is exactly what a draft returns minus the
// send.
func (m *mockResumeHandoffOrchestrator) DraftHandoff(_ context.Context, sessionID string, req orchestrator.HandoffRequest) (orchestrator.HandoffDraftResult, error) {
	m.sessionID = sessionID
	m.instructions = req.Instructions
	return orchestrator.HandoffDraftResult{
		Handoff:  m.result.Handoff,
		Prompt:   m.result.Prompt,
		Attached: m.result.Attached,
	}, m.err
}

func setupResumeHandoffTestRouter(t *testing.T, orch any) *gin.Engine {
	gin.SetMode(gin.TestMode)
	log, err := logger.NewLogger(logger.LoggingConfig{Level: "error", Format: "json"})
	require.NoError(t, err)

	svc := service.NewService(service.Repos{}, nil, log, service.RepositoryDiscoveryConfig{})
	router := gin.New()
	handlers := &MessageHandlers{
		service:      svc,
		logger:       log,
		orchestrator: nil,
	}
	if o, ok := orch.(OrchestratorService); ok {
		handlers.orchestrator = o
	}
	handlers.registerHTTP(router)
	return router
}

// fullMockOrchestrator satisfies both OrchestratorService and resumeHandoffOrchestrator
type fullMockOrchestrator struct {
	resumeRetryOrchestrator
	mockResumeHandoffOrchestrator
}

var (
	_ OrchestratorService       = (*fullMockOrchestrator)(nil)
	_ resumeHandoffOrchestrator = (*fullMockOrchestrator)(nil)
)

func TestHttpResumeWithHandoff_Success(t *testing.T) {
	orch := &fullMockOrchestrator{
		mockResumeHandoffOrchestrator: mockResumeHandoffOrchestrator{
			result: orchestrator.ResumeHandoffResult{
				Handoff: "facts",
				Prompt:  "facts\n\n## Additional instructions\n\nkeep going",
				Sent:    true,
			},
		},
	}
	router := setupResumeHandoffTestRouter(t, orch)

	bodyBytes, _ := json.Marshal(map[string]string{"instructions": "keep going"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/task-sessions/session-123/resume-with-handoff", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var response map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	assert.Equal(t, "facts", response["handoff"])
	assert.Equal(t, "facts\n\n## Additional instructions\n\nkeep going", response["prompt"])
	assert.Equal(t, true, response["sent"])
	assert.Equal(t, "session-123", orch.sessionID)
	assert.Equal(t, "keep going", orch.instructions)

	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "facts", resp["handoff"])
	assert.Equal(t, "facts\n\n## Additional instructions\n\nkeep going", resp["prompt"])
	assert.Equal(t, true, resp["sent"])
}

func TestHttpResumeWithHandoff_EmptyBody(t *testing.T) {
	orch := &fullMockOrchestrator{
		mockResumeHandoffOrchestrator: mockResumeHandoffOrchestrator{
			result: orchestrator.ResumeHandoffResult{
				Handoff: "facts",
				Prompt:  "facts",
				Sent:    true,
			},
		},
	}
	router := setupResumeHandoffTestRouter(t, orch)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/task-sessions/session-123/resume-with-handoff", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "session-123", orch.sessionID)
	assert.Equal(t, "", orch.instructions)
}

func TestHttpResumeWithHandoff_PayloadTooLarge(t *testing.T) {
	orch := &fullMockOrchestrator{}
	router := setupResumeHandoffTestRouter(t, orch)

	largeInstructions := strings.Repeat("A", 33*1024) // 33 KiB > 32 KiB
	bodyBytes, _ := json.Marshal(map[string]string{"instructions": largeInstructions})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/task-sessions/session-123/resume-with-handoff", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestHttpResumeWithHandoff_ErrorCodes(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantError  string
		wantCode   string
	}{
		{
			name:       "not eligible",
			err:        orchestrator.ErrSessionNotEligible,
			wantStatus: http.StatusBadRequest,
			wantError:  "not_eligible",
			wantCode:   "not_eligible",
		},
		{
			name:       "provider unavailable",
			err:        orchestrator.ErrProviderUnavailable,
			wantStatus: http.StatusBadRequest,
			wantError:  "provider_unavailable",
		},
		{
			name:       "extraction failed",
			err:        orchestrator.ErrExtractionFailed,
			wantStatus: http.StatusInternalServerError,
			wantError:  "extraction_failed",
			wantCode:   "extraction_failed",
		},
		{
			name:       "extraction empty",
			err:        orchestrator.ErrResumeHandoffEmpty,
			wantStatus: http.StatusInternalServerError,
			wantError:  "extraction_failed",
			wantCode:   "extraction_failed",
		},
		{
			name:       "context reset failed",
			err:        fmt.Errorf("reset provider: %w", orchestrator.ErrContextResetFailed),
			wantStatus: http.StatusInternalServerError,
			wantError:  "context_reset_failed",
			wantCode:   "context_reset_failed",
		},
		{
			name:       "task completed",
			err:        orchestrator.ErrTaskCompleted,
			wantStatus: http.StatusConflict,
			wantError:  "task_completed",
			wantCode:   "task_completed",
		},
		{
			name:       "prompt dispatch failed",
			err:        fmt.Errorf("agentctl refused: %w", orchestrator.ErrPromptDispatchFailed),
			wantStatus: http.StatusBadGateway,
			wantError:  "prompt_dispatch_failed",
			wantCode:   "prompt_dispatch_failed",
		},
		{
			name:       "task not found",
			err:        repoerrors.ErrTaskNotFound,
			wantStatus: http.StatusNotFound,
			wantError:  "not found",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orch := &fullMockOrchestrator{
				mockResumeHandoffOrchestrator: mockResumeHandoffOrchestrator{
					err: tc.err,
				},
			}
			router := setupResumeHandoffTestRouter(t, orch)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/task-sessions/session-123/resume-with-handoff", nil)
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			require.Equal(t, tc.wantStatus, w.Code)
			var resp map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Equal(t, tc.wantError, resp["error"])
			if tc.wantCode != "" {
				assert.Equal(t, tc.wantCode, resp["error_code"])
			}
		})
	}
}

func TestHttpResumeWithHandoff_SilentNoOpPreventedWhenSentFalse(t *testing.T) {
	orch := &fullMockOrchestrator{
		mockResumeHandoffOrchestrator: mockResumeHandoffOrchestrator{
			result: orchestrator.ResumeHandoffResult{
				Handoff: "extracted facts",
				Prompt:  "composed prompt",
				Sent:    false,
			},
			err: nil,
		},
	}
	router := setupResumeHandoffTestRouter(t, orch)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/task-sessions/session-123/resume-with-handoff", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadGateway, w.Code, "unsent resume must never return HTTP 200")
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "prompt_dispatch_failed", resp["error_code"])
	assert.Equal(t, false, resp["sent"])
	assert.Equal(t, "extracted facts", resp["handoff"])
	assert.Equal(t, "composed prompt", resp["prompt"])
}

func TestHttpResumeWithHandoff_ExtendsWriteDeadlineBeyondServerWriteTimeout(t *testing.T) {
	orch := &fullMockOrchestrator{
		mockResumeHandoffOrchestrator: mockResumeHandoffOrchestrator{
			delay: 150 * time.Millisecond,
			result: orchestrator.ResumeHandoffResult{
				Handoff: "facts",
				Prompt:  "facts",
				Sent:    true,
			},
		},
	}
	router := setupResumeHandoffTestRouter(t, orch)
	srv := httptest.NewUnstartedServer(router)
	srv.Config.WriteTimeout = 60 * time.Millisecond
	srv.Start()
	defer srv.Close()

	resp, err := http.Post(srv.URL+"/api/v1/task-sessions/session-123/resume-with-handoff", "application/json", strings.NewReader(`{}`))
	require.NoError(t, err, "handler must extend write deadline past short server WriteTimeout instead of dropping the connection")
	defer resp.Body.Close()

	require.Equal(t, http.StatusOK, resp.StatusCode)
	var body map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, true, body["sent"])
}

func TestHttpResumeWithHandoff_OrchestratorUnavailable(t *testing.T) {
	router := setupResumeHandoffTestRouter(t, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/task-sessions/session-123/resume-with-handoff", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusInternalServerError, w.Code)
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "orchestrator unavailable", resp["error"])
}
