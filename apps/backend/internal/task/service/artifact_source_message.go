package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kandev/kandev/internal/task/models"
)

// ErrArtifactSourceMessageNotFound reports that no stored tool-invocation
// message could be matched to an artifact revision.
var ErrArtifactSourceMessageNotFound = errors.New("artifact source message not found")

// ArtifactPublishMessageRequest identifies the session, target artifact and
// commit timestamp used to locate the tool invocation that published a saved
// document or plan revision.
type ArtifactPublishMessageRequest struct {
	SessionID     string
	SessionTaskID string
	TargetTaskID  string
	DocumentKey   string
	IsPlan        bool
	PublishedAt   time.Time
}

// toolCallRangeLister is an optional repository capability so existing
// MessageRepository fakes do not need to implement the narrow window read.
type toolCallRangeLister interface {
	ListToolCallMessagesBetween(ctx context.Context, sessionID string, from, to time.Time) ([]*models.Message, error)
}

const artifactPublishMessageWindow = 5 * time.Minute

// ResolveArtifactPublishMessage finds the tool_call message in the producing
// session that published the revision. Matching uses the recorded tool stem,
// the target task/document identity and the closest timestamp to the revision's
// last write; timestamps are never inferred from the viewer's current state.
func (s *Service) ResolveArtifactPublishMessage(
	ctx context.Context,
	req ArtifactPublishMessageRequest,
) (*models.Message, error) {
	if s.messages == nil || req.SessionID == "" || req.TargetTaskID == "" ||
		req.DocumentKey == "" || req.PublishedAt.IsZero() {
		return nil, ErrArtifactSourceMessageNotFound
	}
	lister, ok := s.messages.(toolCallRangeLister)
	if !ok {
		return nil, ErrArtifactSourceMessageNotFound
	}
	from := req.PublishedAt.Add(-artifactPublishMessageWindow)
	to := req.PublishedAt.Add(artifactPublishMessageWindow)
	messages, err := lister.ListToolCallMessagesBetween(ctx, req.SessionID, from, to)
	if err != nil {
		return nil, err
	}
	var best *models.Message
	bestScore := time.Duration(1<<63 - 1)
	for _, message := range messages {
		if message == nil || !artifactPublishMessageMatches(message, req) {
			continue
		}
		score := artifactPublishMessageScore(message, req.PublishedAt)
		if score < bestScore {
			best = message
			bestScore = score
		}
	}
	if best == nil {
		return nil, ErrArtifactSourceMessageNotFound
	}
	return best, nil
}

func artifactPublishMessageMatches(message *models.Message, req ArtifactPublishMessageRequest) bool {
	stem, args := artifactToolStemAndArgs(message)
	if stem == "" {
		return false
	}
	if req.IsPlan {
		if !isPlanPublishStem(stem) {
			return false
		}
	} else {
		if stem != "write_task_document" {
			return false
		}
		key, _ := args["document_key"].(string)
		if strings.TrimSpace(key) != req.DocumentKey {
			return false
		}
	}
	target, _ := args["task_id"].(string)
	target = strings.TrimSpace(target)
	if target == "" || target == "self" {
		target = req.SessionTaskID
	}
	return target == req.TargetTaskID
}

func isPlanPublishStem(stem string) bool {
	switch stem {
	case "create_task_plan", "update_task_plan", "edit_task_plan", "restore_task_plan_revision":
		return true
	default:
		return false
	}
}

func artifactPublishMessageScore(message *models.Message, publishedAt time.Time) time.Duration {
	score := absDuration(message.CreatedAt.Sub(publishedAt))
	if !message.UpdatedAt.IsZero() {
		if updated := absDuration(message.UpdatedAt.Sub(publishedAt)); updated < score {
			score = updated
		}
	}
	return score
}

func absDuration(value time.Duration) time.Duration {
	if value < 0 {
		return -value
	}
	return value
}

// artifactToolStemAndArgs extracts the Kandev tool stem and the agent-supplied
// arguments from a tool_call message's normalized generic metadata. It accepts
// ACP's nested raw_input arguments as well as already-flattened inputs.
func artifactToolStemAndArgs(message *models.Message) (string, map[string]any) {
	name, input := artifactToolNameAndInput(message.Metadata)
	if name == "" {
		name = strings.TrimSpace(message.Content)
	}
	return artifactToolStem(name), artifactToolArgs(input)
}

func artifactToolNameAndInput(metadata map[string]any) (string, map[string]any) {
	normalized, _ := metadata["normalized"].(map[string]any)
	generic, _ := normalized["generic"].(map[string]any)
	if generic == nil {
		return "", nil
	}
	name, _ := generic["name"].(string)
	input, _ := generic["input"].(map[string]any)
	return strings.TrimSpace(name), input
}

func artifactToolArgs(input map[string]any) map[string]any {
	args := make(map[string]any, len(input))
	for key, value := range input {
		if key != "raw_input" {
			args[key] = value
		}
	}
	rawInput, _ := input["raw_input"].(map[string]any)
	if rawInput == nil {
		return args
	}
	for _, key := range []string{"arguments", "args"} {
		if nested, ok := rawInput[key].(map[string]any); ok {
			for nestedKey, value := range nested {
				args[nestedKey] = value
			}
			return args
		}
	}
	for rawKey, value := range rawInput {
		args[rawKey] = value
	}
	return args
}

func artifactToolStem(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ""
	}
	prefixes := []string{
		"mcp__kandev__", "mcp.kandev.", "kandev/", "kandev: ", "kandev-",
		"mcp__kandev-configuration__", "mcp.kandev-configuration.",
		"mcp__kandev-rich-output__", "mcp.kandev-rich-output.",
	}
	for _, prefix := range prefixes {
		if strings.HasPrefix(trimmed, prefix) {
			trimmed = strings.TrimPrefix(trimmed, prefix)
			break
		}
	}
	if strings.ContainsAny(trimmed, "/.") || strings.Contains(trimmed, "__") {
		return ""
	}
	if !strings.HasSuffix(trimmed, "_kandev") {
		return ""
	}
	return strings.TrimSuffix(trimmed, "_kandev")
}
