package acp

import (
	"errors"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"
	"github.com/kandev/kandev/internal/agentctl/types/streams"
)

func TestSelectSessionModeOptionReturnsTypedNotAdvertisedError(t *testing.T) {
	_, _, err := selectSessionModeOption([]streams.ConfigOption{{
		Type: "select", ID: "mode", Category: string(acpsdk.SessionConfigOptionCategoryMode),
		Options: []streams.ConfigOptionValue{{Value: "default"}},
	}}, nil, "agent-full-access", "")
	if !errors.Is(err, streams.ErrSessionModeNotAdvertised) {
		t.Fatalf("error = %v, want ErrSessionModeNotAdvertised", err)
	}
}
