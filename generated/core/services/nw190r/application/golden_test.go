package application_test

import (
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/pkg/rpgops"
)

// NW190R's only numeric field is RRN (4,0), the subfile relative record number that LOAD
// resets with Z-ADD 0 and bumps with ADD 1 while RRN < 300. These golden tests pin the
// RPG decimal semantics of that field and of the operations of the source with exact
// decimal strings.

func pic(t *testing.T, digits, scale int) cobolnum.Pic {
	t.Helper()
	p, err := rpgops.NewPic(digits, scale)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func dec(t *testing.T, p cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func num(t *testing.T, p cobolnum.Pic, s string) cobolnum.Num { return dec(t, p, s).Num() }

func same(t *testing.T, p cobolnum.Pic, got cobolnum.Dec, want string) {
	t.Helper()
	if got.Cmp(dec(t, p, want)) != 0 {
		t.Fatalf("got %s want %s", got.Plain(), want)
	}
}

func TestRRN_ZAddZeroAndAddOneUpToTheLimit(t *testing.T) {
	rrn := pic(t, 4, 0)
	r, err := rpgops.ZAdd(rrn, num(t, rrn, "0"), false)
	if err != nil || r.Overflow {
		t.Fatal(err)
	}
	same(t, rrn, r.Dec, "0")
	for _, c := range []struct{ from, to string }{{"0", "1"}, {"299", "300"}, {"9998", "9999"}} {
		r, err := rpgops.Add(rrn, num(t, rrn, c.from), num(t, rrn, "1"), false)
		if err != nil || r.Overflow {
			t.Fatalf("%s: %v", c.from, err)
		}
		same(t, rrn, r.Dec, c.to)
	}
}

func TestRRN_HighOrderTruncationOnStore(t *testing.T) {
	rrn := pic(t, 4, 0)
	r, err := rpgops.Add(rrn, num(t, rrn, "9999"), num(t, rrn, "1"), false)
	if err != nil || !r.Overflow {
		t.Fatalf("overflow %v err %v", r.Overflow, err)
	}
	same(t, rrn, r.Dec, "0")
	three := pic(t, 3, 0)
	r, err = rpgops.Add(three, num(t, three, "999"), num(t, three, "1"), false)
	if err != nil || !r.Overflow {
		t.Fatalf("overflow %v err %v", r.Overflow, err)
	}
	same(t, three, r.Dec, "0")
}

func TestRRN_NegativeValueAndSubtract(t *testing.T) {
	rrn := pic(t, 4, 0)
	r, err := rpgops.Sub(rrn, num(t, rrn, "0"), num(t, rrn, "1"), false)
	if err != nil || r.Overflow {
		t.Fatal(err)
	}
	same(t, rrn, r.Dec, "-1")
	z, err := rpgops.ZSub(rrn, num(t, rrn, "-9999"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, rrn, z.Dec, "9999")
}

func TestDecimalsBeyondTheFieldAreDroppedOrRoundedHalfAway(t *testing.T) {
	two := pic(t, 7, 2)
	wide := pic(t, 7, 3)
	r, err := rpgops.ZAdd(two, num(t, wide, "12.349"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, two, r.Dec, "12.34")
	r, err = rpgops.ZAdd(two, num(t, wide, "-0.005"), true)
	if err != nil {
		t.Fatal(err)
	}
	same(t, two, r.Dec, "-0.01")
	r, err = rpgops.ZAdd(two, num(t, wide, "-0.005"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, two, r.Dec, "0")
}

func TestDivAndMvr(t *testing.T) {
	three := pic(t, 3, 0)
	five := pic(t, 5, 0)
	q, rem, err := rpgops.Div(three, num(t, five, "12345"), num(t, five, "10"), false)
	if err != nil || !q.Overflow {
		t.Fatalf("overflow %v err %v", q.Overflow, err)
	}
	same(t, three, q.Dec, "234")
	m, err := rpgops.Mvr(three, rem)
	if err != nil {
		t.Fatal(err)
	}
	same(t, three, m.Dec, "5")
	q, rem, err = rpgops.Div(three, num(t, five, "-13"), num(t, five, "4"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, three, q.Dec, "-3")
	if m, err = rpgops.Mvr(three, rem); err != nil {
		t.Fatal(err)
	}
	same(t, three, m.Dec, "-1")
}

func TestDivideByZeroIsAnErrorAndLeavesTheResult(t *testing.T) {
	three := pic(t, 3, 0)
	_, _, err := rpgops.Div(three, num(t, three, "7"), num(t, three, "0"), false)
	if !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("got %v", err)
	}
}

func TestMultAtTheFieldLimit(t *testing.T) {
	rrn := pic(t, 4, 0)
	r, err := rpgops.Mult(rrn, num(t, rrn, "9999"), num(t, rrn, "1"), false)
	if err != nil || r.Overflow {
		t.Fatal(err)
	}
	same(t, rrn, r.Dec, "9999")
	r, err = rpgops.Mult(rrn, num(t, rrn, "100"), num(t, rrn, "100"), false)
	if err != nil || !r.Overflow {
		t.Fatalf("overflow %v err %v", r.Overflow, err)
	}
	same(t, rrn, r.Dec, "0")
}
