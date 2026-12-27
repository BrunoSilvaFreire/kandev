// @doc-scout 2026-12-24 agent=claude/claude-opus-5-6 session=claude:eeb74d11-d147-4002-b478-c6ae7bd517b0 plan=docs/plans/2026-12-23-agent-coordination-v3/README.md
//
// Purpose: open an issue for a finding an agent reported.
// Connections: called by mcp/handlers/review_rules.go through AgentIssueOpener;
// wired in backendapp/helpers.go only when the user turned it on.
// Caveats: uses the workspace's automation identity, never a user's own token.

package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

type issuePayload struct {
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Labels []string `json:"labels,omitempty"`
}

type issueCreator interface {
	createIssue(ctx context.Context, owner, repo string, payload []byte) (string, error)
}

type createdIssue struct {
	HTMLURL string `json:"html_url"`
}

// OpenAgentIssue opens the issue and returns its web address.
func (s *Service) OpenAgentIssue(ctx context.Context, workspaceID, owner, repo, title, body string, labels []string) (string, error) {
	if err := s.ensureRepositoryInWorkspaceScope(ctx, workspaceID, owner, repo); err != nil {
		return "", err
	}
	resolved, err := s.resolveAutomationClient(ctx, workspaceID, owner, repo)
	if err != nil {
		return "", err
	}
	if err := requireGitHubCapability(resolved, CapabilityIssueWrite); err != nil {
		return "", err
	}
	creator, ok := resolved.Client.(issueCreator)
	if !ok {
		return "", errors.New("this GitHub connection cannot open issues")
	}
	payload, err := json.Marshal(issuePayload{Title: title, Body: body, Labels: labels})
	if err != nil {
		return "", err
	}
	return creator.createIssue(withGitHubOperationFence(ctx, s, workspaceID, resolved), owner, repo, payload)
}

func issuesEndpoint(owner, repo string) string {
	return fmt.Sprintf("/repos/%s/%s/issues", url.PathEscape(owner), url.PathEscape(repo))
}

func (c *GHClient) createIssue(ctx context.Context, owner, repo string, payload []byte) (string, error) {
	out, err := c.runWithStdin(ctx, payload, "api", issuesEndpoint(owner, repo), "-X", "POST", "--input", "-")
	if err != nil {
		return "", fmt.Errorf("open issue: %w", err)
	}
	var issue createdIssue
	if err := json.Unmarshal([]byte(out), &issue); err != nil {
		return "", fmt.Errorf("decode opened issue: %w", err)
	}
	return issue.HTMLURL, nil
}

func (c *PATClient) createIssue(ctx context.Context, owner, repo string, payload []byte) (string, error) {
	var issue createdIssue
	if err := c.postJSON(ctx, issuesEndpoint(owner, repo), payload, &issue); err != nil {
		return "", fmt.Errorf("open issue: %w", err)
	}
	return issue.HTMLURL, nil
}
