package domain_test

import (
	"testing"

	"milton_prism/core/services/nw190r/domain"
	"milton_prism/core/shared/domainerr"
)

func TestFit(t *testing.T) {
	for _, c := range []struct {
		n    int
		in   string
		want string
	}{
		{5, "AB", "AB   "}, {5, "ABCDEFG", "ABCDE"}, {3, "", "   "}, {4, "Müll", "Müll"}, {3, "Müll", "Mül"},
	} {
		if got := domain.Fit(c.n, c.in); got != c.want {
			t.Errorf("Fit(%d,%q)=%q want %q", c.n, c.in, got, c.want)
		}
	}
}

func TestSameFieldIgnoresTrailingBlanks(t *testing.T) {
	if !domain.SameField("AB   ", "AB") || domain.SameField("AB", "ABC") || domain.SameField(" AB", "AB") {
		t.Fatal("blank padding comparison")
	}
}

func TestCheckLen(t *testing.T) {
	if err := domain.CheckLen("W1POS", "12345678901234567890", 20); err != nil {
		t.Fatal(err)
	}
	err := domain.CheckLen("W1POS", "123456789012345678901", 20)
	if k, msg := domainerr.KindOf(err); k != domainerr.InvalidArgument || msg != "W1POS must be at most 20 characters" {
		t.Fatalf("got %v %q", k, msg)
	}
}
