package handlers

import (
	"context"
	"testing"

	"github.com/kandev/kandev/internal/auth/authn"
)

func TestHumanCoordinatorOverrideAllowed(t *testing.T) {
	if humanCoordinatorOverrideAllowed(context.Background()) {
		t.Fatal("anonymous context allowed a coordinator override")
	}
	ctx := authn.WithIdentity(context.Background(), authn.Identity{UserID: "human-user"})
	if !humanCoordinatorOverrideAllowed(ctx) {
		t.Fatal("authenticated human context was refused a coordinator override")
	}
}
