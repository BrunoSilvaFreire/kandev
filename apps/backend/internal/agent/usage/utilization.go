package usage

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// MaxUtilizationProfileIDs bounds one batch utilization request so a caller can
// never turn the computation into an unbounded fan-out of provider calls.
const MaxUtilizationProfileIDs = 50

// maxUtilizationConcurrency bounds in-flight provider fetches per request.
const maxUtilizationConcurrency = 8

// Utilization state values shared by every caller of the batch computation.
const (
	UtilizationStateKnown       = "known"
	UtilizationStateUnknown     = "unknown"
	UtilizationStateUnavailable = "unavailable"
)

// UtilizationProvider fetches subscription utilization for one agent profile.
// A nil provider degrades every item to unknown rather than failing the request.
type UtilizationProvider interface {
	GetUsage(ctx context.Context, profileID string) (*ProviderUsage, error)
}

// UtilizationModelProvider supplies the configured model when a usage provider
// can resolve it. It is optional to preserve unknown semantics for alternate
// providers.
type UtilizationModelProvider interface {
	ProfileModel(ctx context.Context, profileID string) (string, error)
}

// UtilizationItem is one profile's utilization in a batch result.
type UtilizationItem struct {
	ProfileID    string         `json:"profile_id"`
	State        string         `json:"state"`
	RemainingPct *float64       `json:"remaining_pct,omitempty"`
	Utilization  *ProviderUsage `json:"utilization,omitempty"`
}

// NormalizeUtilizationProfileIDs trims, de-duplicates, sorts, and bounds a
// caller-supplied profile id list.
func NormalizeUtilizationProfileIDs(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("profile_ids is required")
	}
	seen := make(map[string]struct{}, len(raw))
	ids := make([]string, 0, len(raw))
	for _, value := range raw {
		id := strings.TrimSpace(value)
		if id == "" {
			return nil, fmt.Errorf("profile_ids must not contain empty values")
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) > MaxUtilizationProfileIDs {
		return nil, fmt.Errorf("at most %d profile ids allowed", MaxUtilizationProfileIDs)
	}
	sort.Strings(ids)
	return ids, nil
}

// CollectUtilization returns bounded, deterministic subscription utilization for
// the requested concrete profiles. Provider errors are candidate-local: one
// unavailable profile never fails the batch. A nil provider reports unknown for
// every item.
func CollectUtilization(ctx context.Context, provider UtilizationProvider, ids []string) []UtilizationItem {
	items := make([]UtilizationItem, len(ids))
	sem := make(chan struct{}, maxUtilizationConcurrency)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, id string) {
			defer wg.Done()
			defer func() { <-sem }()
			items[i] = utilizationItem(ctx, provider, id)
		}(i, id)
	}
	wg.Wait()
	return items
}

func utilizationItem(ctx context.Context, provider UtilizationProvider, id string) UtilizationItem {
	item := UtilizationItem{ProfileID: id, State: UtilizationStateUnknown}
	if provider == nil {
		return item
	}
	value, err := provider.GetUsage(ctx, id)
	if err != nil {
		item.State = UtilizationStateUnavailable
		return item
	}
	model := ""
	if modelProvider, ok := provider.(UtilizationModelProvider); ok {
		model, _ = modelProvider.ProfileModel(ctx, id)
	}
	remaining, known := RemainingPct(value, model)
	if !known {
		return item
	}
	item.State = UtilizationStateKnown
	item.RemainingPct = &remaining
	item.Utilization = value
	return item
}
