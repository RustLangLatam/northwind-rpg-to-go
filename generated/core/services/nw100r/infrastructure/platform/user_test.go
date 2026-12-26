package platform_test

import (
	"context"
	"testing"

	"milton_prism/core/services/nw100r/infrastructure/platform"
)

func TestJobUser_NoCallerIsBlank(t *testing.T) {
	if got := (platform.CallerUser{}).JobUser(context.Background()); got != "" {
		t.Fatalf("%q", got)
	}
}
