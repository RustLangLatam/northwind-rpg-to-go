package domain_test

import (
	"errors"
	"testing"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/core/shared/domainerr"
)

func TestFitCutsAndPadsByCharacters(t *testing.T) {
	cases := []struct {
		n       int
		in, out string
	}{
		{5, "AB", "AB   "},
		{5, "ABCDEFG", "ABCDE"},
		{3, "", "   "},
		{4, "Ünï", "Ünï "},
		{2, "Ünïcode", "Ün"},
	}
	for _, c := range cases {
		if got := domain.Fit(c.n, c.in); got != c.out {
			t.Errorf("Fit(%d,%q) = %q, want %q", c.n, c.in, got, c.out)
		}
	}
}

func TestMovelKeepsTheTailOfTheField(t *testing.T) {
	cases := []struct {
		n             int
		cur, src, out string
	}{
		{10, "ABCDEFGHIJ", "xyz", "xyzDEFGHIJ"},
		{4, "ABCD", "123456", "1234"},
		{4, "AB", "x", "x B  "[:0] + "xB  "},
		{5, "ABCDE", "", "ABCDE"},
		{5, "ABCDE", "Üb", "ÜbCDE"},
	}
	for _, c := range cases {
		if got := domain.Movel(c.n, c.cur, c.src); got != c.out {
			t.Errorf("Movel(%d,%q,%q) = %q, want %q", c.n, c.cur, c.src, got, c.out)
		}
	}
}

func TestErrorKinds(t *testing.T) {
	if k, msg := domainerr.KindOf(domain.InvalidArgument("NW24102", "x")); k != domainerr.InvalidArgument || msg != "NW24102: x" {
		t.Fatalf("%v %q", k, msg)
	}
	err := domain.FailedPrecondition(domain.CodeNotOnScreen, "y")
	if !domainerr.Is(err, domainerr.FailedPrecondition) || errors.Unwrap(err) != nil {
		t.Fatalf("%v", err)
	}
}
