package main

import (
	"errors"
	"testing"

	"milton_prism/pkg/db2access"
)

func TestPermanentOpenErrors(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{&db2access.Error{SQLState: "28000"}, true},
		{&db2access.Error{SQLState: db2access.SQLStateCCSIDMismatch}, true},
		{&db2access.Error{SQLState: "08001"}, false},
		{errors.New("dial"), false},
	}
	for _, c := range cases {
		if got := permanent(c.err); got != c.want {
			t.Errorf("%v: %v", c.err, got)
		}
	}
}
