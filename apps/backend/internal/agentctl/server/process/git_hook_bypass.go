package process

import (
	"context"

	"github.com/kandev/kandev/internal/agentctl/server/adapter"
	"github.com/kandev/kandev/internal/agentctl/types/streams"
	"github.com/kandev/kandev/internal/common/securityutil"
	"go.uber.org/zap"
)

// GitHookBypassCheckRequest is sent to the backend when a shell permission
// request carries a git mutation with --no-verify or --no-gpg-sign.
type GitHookBypassCheckRequest struct {
	TaskID     string `json:"task_id"`
	SessionID  string `json:"session_id"`
	ToolCallID string `json:"tool_call_id"`
	Flag       string `json:"flag"`
	Command    string `json:"command"`
}

// GitHookBypassCheckResponse is the backend waiver decision.
type GitHookBypassCheckResponse struct {
	Allowed  bool                      `json:"allowed"`
	WaiverID string                    `json:"waiver_id,omitempty"`
	Denial   *streams.PermissionDenial `json:"denial,omitempty"`
}

// GitHookBypassChecker checks and atomically consumes a matching one-shot
// waiver on the backend, or records a git_hook_bypass_denied conduct event.
type GitHookBypassChecker func(ctx context.Context, req GitHookBypassCheckRequest) (GitHookBypassCheckResponse, error)

// SetGitHookBypassChecker configures the backend round-trip used by the A5
// hook-bypass guardrail before any auto-approve or pending permission runs.
func (m *Manager) SetGitHookBypassChecker(checker GitHookBypassChecker) {
	m.gitHookBypassMu.Lock()
	defer m.gitHookBypassMu.Unlock()
	m.gitHookBypassChecker = checker
}

func (m *Manager) getGitHookBypassChecker() GitHookBypassChecker {
	m.gitHookBypassMu.RLock()
	defer m.gitHookBypassMu.RUnlock()
	return m.gitHookBypassChecker
}

func (m *Manager) enforceGitHookBypassGuard(ctx context.Context, req *adapter.PermissionRequest) (*adapter.PermissionDenial, bool) {
	if req == nil {
		return nil, false
	}
	flag, command, matched := securityutil.DetectGitHookBypass(req.ActionType, req.Title, req.ToolName, req.ActionDetails)
	if !matched {
		return nil, false
	}
	denial := &adapter.PermissionDenial{
		Code: streams.PermissionDenialCodeGitHookBypassDenied,
		Flag: flag,
	}
	checker := m.getGitHookBypassChecker()
	if checker == nil {
		m.logger.Warn("git hook bypass refused: backend waiver checker unavailable",
			zap.String("flag", flag),
			zap.String("tool_call_id", req.ToolCallID))
		return denial, true
	}
	taskID := ""
	sessionID := req.SessionID
	if m.cfg != nil {
		taskID = m.cfg.TaskID
		if m.cfg.SessionID != "" {
			sessionID = m.cfg.SessionID
		}
	}
	resp, err := checker(ctx, GitHookBypassCheckRequest{
		TaskID:     taskID,
		SessionID:  sessionID,
		ToolCallID: req.ToolCallID,
		Flag:       flag,
		Command:    command,
	})
	if err != nil {
		m.logger.Warn("git hook bypass refused: waiver check failed",
			zap.String("flag", flag),
			zap.String("tool_call_id", req.ToolCallID),
			zap.Error(err))
		return denial, true
	}
	if !resp.Allowed {
		if resp.Denial != nil && resp.Denial.Code != "" {
			return resp.Denial, true
		}
		return denial, true
	}
	m.logger.Info("git hook bypass permitted by recorded waiver",
		zap.String("flag", flag),
		zap.String("waiver_id", resp.WaiverID),
		zap.String("tool_call_id", req.ToolCallID))
	return nil, false
}
