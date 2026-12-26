package grpc_handlers

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/metadata"
)

func TestRequestIDPrefersHeaderThenGeneratesOne(t *testing.T) {
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-request-id", "abc-123"))
	if got := requestID(ctx); got != "abc-123" {
		t.Fatalf("got %q", got)
	}
	a, b := requestID(context.Background()), requestID(context.Background())
	if !strings.HasPrefix(a, "nw700r-") || a == b {
		t.Fatalf("generated ids %q %q", a, b)
	}
}
