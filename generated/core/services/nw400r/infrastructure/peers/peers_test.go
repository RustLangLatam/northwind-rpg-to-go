package peers_test

import (
	"context"
	"testing"
	"time"

	"milton_prism/core/services/nw400r/infrastructure/peers"
	"milton_prism/core/shared/domainerr"
)

func TestUnconfiguredPeersAreUnavailable(t *testing.T) {
	c, err := peers.New(peers.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Nw300r(context.Background()); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("%v", err)
	}
	if _, err := c.Nw500r(context.Background(), "CAT"); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("%v", err)
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestConfiguredPeerFailsLoudlyWhenUnreachable(t *testing.T) {
	c, err := peers.New(peers.Config{Nw300rAddr: "127.0.0.1:1", Nw500rAddr: "127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if s, err := c.Nw300r(ctx); err == nil || s != "" {
		t.Fatalf("%q %v", s, err)
	}
	if s, err := c.Nw500r(ctx, "CAT"); err == nil || s != "" {
		t.Fatalf("%q %v", s, err)
	}
	if _, err := c.Nw500r(ctx, "CATX"); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("%v", err)
	}
}
