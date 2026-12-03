package cli

import (
	"context"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

func TestEndpointApprovalIsAskedOnceAndCleared(t *testing.T) {
	env := tuiEnv(t)
	a := &App{Env: env}
	var asked []scripts.Request
	approve := func(_ context.Context, r scripts.Request) (bool, error) { asked = append(asked, r); return true, nil }
	ctx := context.Background()
	const ep = "https://llm.example.com"

	if ok, _ := a.endpointApprover("moon-l", approve)(ctx, ep, false); ok || len(asked) != 0 {
		t.Fatalf("a check without asking approved or asked: %v %v", ok, asked)
	}
	if ok, err := a.endpointApprover("moon-l", approve)(ctx, ep, true); !ok || err != nil || len(asked) != 1 || asked[0].Endpoint != ep {
		t.Fatalf("ask: %v %v %+v", ok, err, asked)
	}
	if ok, _ := a.endpointApprover("moon-l", nil)(ctx, ep, true); !ok || len(asked) != 1 {
		t.Fatalf("a stored approval must not ask again: %v %d", ok, len(asked))
	}
	if ok, _ := a.endpointApprover("moon-l", nil)(ctx, ep+"/other", true); ok {
		t.Fatal("another URL was approved")
	}
	if ok, _ := a.endpointApprover("moon-x", nil)(ctx, ep, true); ok {
		t.Fatal("another moon's approval was used")
	}
	if err := scripts.ClearApprovals(env.DataDir, "moon-l"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.endpointApprover("moon-l", nil)(ctx, ep, true); ok {
		t.Fatal("approval survived a reinstall")
	}
}
