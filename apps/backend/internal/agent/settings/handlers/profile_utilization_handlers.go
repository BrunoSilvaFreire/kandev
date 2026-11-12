package handlers

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	agentusage "github.com/kandev/kandev/internal/agent/usage"
)

// ProfileUsageProvider fetches subscription utilization for one agent profile.
// A nil provider degrades every item to unknown rather than failing the request.
type ProfileUsageProvider = agentusage.UtilizationProvider

// ProfileUsageModelProvider supplies the configured model when a usage
// provider can resolve it. It is optional to preserve unknown semantics for
// alternate providers.
type ProfileUsageModelProvider = agentusage.UtilizationModelProvider

// SetProfileUsageProvider wires the shared usage adapter into the batch
// utilization endpoint. Safe to leave unset; the endpoint then reports unknown.
func (h *Handlers) SetProfileUsageProvider(provider ProfileUsageProvider) {
	h.profileUsage = provider
}

type profileUtilizationRequest struct {
	ProfileIDs []string `json:"profile_ids"`
}

type profileUtilizationItem = agentusage.UtilizationItem

type profileUtilizationResponse struct {
	Profiles []profileUtilizationItem `json:"profiles"`
}

// httpProfileUtilization returns bounded, deterministic subscription
// utilization for the requested concrete profiles. Provider errors are
// candidate-local: one unavailable profile never fails the batch.
func (h *Handlers) httpProfileUtilization(c *gin.Context) {
	var body profileUtilizationRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload"})
		return
	}
	ids, err := normalizeProfileUtilizationIDs(body.ProfileIDs)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	items := h.collectProfileUtilization(c.Request.Context(), ids)
	c.JSON(http.StatusOK, profileUtilizationResponse{Profiles: items})
}

func normalizeProfileUtilizationIDs(raw []string) ([]string, error) {
	return agentusage.NormalizeUtilizationProfileIDs(raw)
}

func (h *Handlers) collectProfileUtilization(ctx context.Context, ids []string) []profileUtilizationItem {
	return agentusage.CollectUtilization(ctx, h.profileUsage, ids)
}

func (h *Handlers) profileUtilizationItem(ctx context.Context, id string) profileUtilizationItem {
	items := agentusage.CollectUtilization(ctx, h.profileUsage, []string{id})
	return items[0]
}
