package nw520r_test

import (
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/pkg/rpgops"
)

// NW520R's one numeric field is RRN, the subfile's relative record number (4 digits, no
// decimals: `Z-ADD 0 RRN`, `ADD 1 RRN`, `RRN IFGT 0`; qrpglesrc/nw520r.rpgle:57-60).
// These golden tests pin the RPG numeric rules the port relies on, with exact decimal
// strings only.

func pic(t *testing.T, digits, scale int) cobolnum.Pic {
	t.Helper()
	p, err := rpgops.NewPic(digits, scale)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func num(t *testing.T, s string) cobolnum.Num {
	t.Helper()
	n, err := cobolnum.ParseNum(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func sameValue(t *testing.T, p cobolnum.Pic, got cobolnum.Dec, want string) {
	t.Helper()
	w, _, err := p.ParseDec(want, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cmp(w) != 0 {
		t.Fatalf("got %s, want %s", got.Plain(), want)
	}
}

func TestRRN_ZAddAndAddAtTheLimits(t *testing.T) {
	rrn := pic(t, 4, 0)
	r, err := rpgops.ZAdd(rrn, num(t, "0"), false)
	if err != nil || r.Overflow {
		t.Fatal(err, r.Overflow)
	}
	sameValue(t, rrn, r.Dec, "0")
	r, err = rpgops.Add(rrn, r.Num(), num(t, "1"), false)
	if err != nil {
		t.Fatal(err)
	}
	sameValue(t, rrn, r.Dec, "1")
	// The field's limit, and one more: the high-order digit is lost, no error.
	r, err = rpgops.ZAdd(rrn, num(t, "9999"), false)
	if err != nil || r.Overflow {
		t.Fatal(err, r.Overflow)
	}
	sameValue(t, rrn, r.Dec, "9999")
	r, err = rpgops.Add(rrn, r.Num(), num(t, "1"), false)
	if err != nil || !r.Overflow {
		t.Fatalf("err %v overflow %v", err, r.Overflow)
	}
	sameValue(t, rrn, r.Dec, "0")
}

func TestHighOrderTruncationOnStore(t *testing.T) {
	p := pic(t, 3, 0)
	r, err := rpgops.Add(p, num(t, "999"), num(t, "1"), false)
	if err != nil || !r.Overflow {
		t.Fatalf("err %v overflow %v", err, r.Overflow)
	}
	sameValue(t, p, r.Dec, "0")
	r, err = rpgops.Add(p, num(t, "-999"), num(t, "-1"), false)
	if err != nil || !r.Overflow {
		t.Fatalf("err %v overflow %v", err, r.Overflow)
	}
	sameValue(t, p, r.Dec, "0")
	r, err = rpgops.ZSub(p, num(t, "999"), false)
	if err != nil || r.Overflow {
		t.Fatal(err)
	}
	sameValue(t, p, r.Dec, "-999")
}

func TestDecimalsBeyondTheFieldAreDroppedOrHalfAdjusted(t *testing.T) {
	p := pic(t, 7, 2)
	r, err := rpgops.ZAdd(p, num(t, "12.349"), false)
	if err != nil || r.Overflow {
		t.Fatal(err)
	}
	sameValue(t, p, r.Dec, "12.34")
	r, err = rpgops.ZAdd(p, num(t, "12.349"), true)
	if err != nil {
		t.Fatal(err)
	}
	sameValue(t, p, r.Dec, "12.35")
	r, err = rpgops.ZAdd(p, num(t, "-0.005"), true)
	if err != nil {
		t.Fatal(err)
	}
	sameValue(t, p, r.Dec, "-0.01")
	r, err = rpgops.ZAdd(p, num(t, "-0.005"), false)
	if err != nil {
		t.Fatal(err)
	}
	sameValue(t, p, r.Dec, "0")
	r, err = rpgops.Mult(p, num(t, "-1.5"), num(t, "2.25"), false)
	if err != nil {
		t.Fatal(err)
	}
	sameValue(t, p, r.Dec, "-3.37")
	r, err = rpgops.Sub(p, num(t, "10"), num(t, "0.015"), true)
	if err != nil {
		t.Fatal(err)
	}
	sameValue(t, p, r.Dec, "9.99")
}

func TestDivAndMvr(t *testing.T) {
	p := pic(t, 3, 0)
	q, rem, err := rpgops.Div(p, num(t, "12345"), num(t, "10"), false)
	if err != nil || !q.Overflow {
		t.Fatalf("err %v overflow %v", err, q.Overflow)
	}
	sameValue(t, p, q.Dec, "234")
	m, err := rpgops.Mvr(p, rem)
	if err != nil {
		t.Fatal(err)
	}
	sameValue(t, p, m.Dec, "5")

	q, rem, err = rpgops.Div(p, num(t, "-13"), num(t, "4"), false)
	if err != nil || q.Overflow {
		t.Fatal(err)
	}
	sameValue(t, p, q.Dec, "-3")
	m, err = rpgops.Mvr(p, rem)
	if err != nil {
		t.Fatal(err)
	}
	sameValue(t, p, m.Dec, "-1")
}

func TestDivideByZeroIsAnErrorAndLeavesTheResultAlone(t *testing.T) {
	p := pic(t, 3, 0)
	before, err := rpgops.ZAdd(p, num(t, "42"), false)
	if err != nil {
		t.Fatal(err)
	}
	q, _, err := rpgops.Div(p, num(t, "7"), num(t, "0"), false)
	if !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("%v", err)
	}
	if q.Dec.Valid() {
		t.Fatalf("a quotient was stored: %s", q.Plain())
	}
	sameValue(t, p, before.Dec, "42") // the caller's field is the value it had
}

func TestRRNGreaterThanZeroTest(t *testing.T) {
	rrn := pic(t, 4, 0)
	zero := num(t, "0")
	r, err := rpgops.ZAdd(rrn, zero, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Num().Cmp(zero) > 0 { // RRN IFGT 0
		t.Fatal("0 is not greater than 0")
	}
	r, err = rpgops.Add(rrn, r.Num(), num(t, "1"), false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Num().Cmp(zero) <= 0 {
		t.Fatal("1 is greater than 0")
	}
}
