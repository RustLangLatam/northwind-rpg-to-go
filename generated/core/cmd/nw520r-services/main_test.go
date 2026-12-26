package main

import (
	"context"
	"errors"
	"testing"

	"milton_prism/pkg/db2access"
)

func TestPermanent(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"rejected sign-on", &db2access.Error{Op: "connect", SQLState: "28000"}, true},
		{"unjournaled table", &db2access.Error{Op: "startup", SQLState: "55019", SQLCode: -7008}, true},
		{"host down", &db2access.Error{Op: "connect", SQLState: "08001"}, false},
		{"configuration refused before connecting", errors.New("invalid configuration"), true},
		{"canceled", context.Canceled, false},
		{"deadline", context.DeadlineExceeded, false},
	}
	for _, c := range cases {
		if got := permanent(c.err); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}
