package nw500r_test

import (
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/pkg/rpgops"
)

// NW500R has no numeric field on its contract: every screen and file field is character
// (CODTBL is all CHAR). Its numeric work is the subfile relative record number RRN (4,0)
// and the LOOKUP index X (3,0). These golden tests pin the decimal rules of those two fields
// through rpgops, with exact decimal strings.

func goldenPic(t *testing.T, digits, scale int) cobolnum.Pic {
	t.Helper()
	p, err := rpgops.NewPic(digits, scale)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func goldenNum(t *testing.T, s string) cobolnum.Num {
	t.Helper()
	n, err := cobolnum.ParseNum(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRRNLimitsAndTruncation(t *testing.T) {
	rrn := goldenPic(t, 4, 0)
	// ADD 1 RRN at the field limit loses the high-order digit, with Overflow and no error.
	r, err := rpgops.Add(rrn, goldenNum(t, "9999"), goldenNum(t, "1"), false)
	if err != nil || !r.Overflow || r.Plain() != "0" && r.Plain() != "0000" {
		t.Fatalf("%q overflow=%v %v", r.Plain(), r.Overflow, err)
	}
	// 200 is the subfile load limit: RRN CABEQ 200 compares by Cmp.
	r, err = rpgops.Add(rrn, goldenNum(t, "199"), goldenNum(t, "1"), false)
	if err != nil || r.Overflow || r.Dec.Cmp(mustDec(t, rrn, "200")) != 0 {
		t.Fatalf("%q %v", r.Plain(), err)
	}
	// X (3,0): 999 ADD 1 stores 000.
	x := goldenPic(t, 3, 0)
	r, err = rpgops.Add(x, goldenNum(t, "999"), goldenNum(t, "1"), false)
	if err != nil || !r.Overflow || r.Dec.Cmp(mustDec(t, x, "0")) != 0 {
		t.Fatalf("%q %v", r.Plain(), err)
	}
	// Z-ADD 0 clears RRN.
	z, err := rpgops.ZAdd(rrn, goldenNum(t, "0"), false)
	if err != nil || z.Dec.Cmp(mustDec(t, rrn, "0")) != 0 {
		t.Fatal(z.Plain(), err)
	}
}

func mustDec(t *testing.T, p cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDecimalTruncationRoundingNegativeAndDivision(t *testing.T) {
	two := goldenPic(t, 5, 2)
	// Decimals beyond the field are dropped without (H) and rounded half away from zero with (H).
	r, _ := rpgops.ZAdd(two, goldenNum(t, "12.349"), false)
	if r.Dec.Cmp(mustDec(t, two, "12.34")) != 0 {
		t.Fatalf("%s", r.Plain())
	}
	r, _ = rpgops.ZAdd(two, goldenNum(t, "-0.005"), true)
	if r.Dec.Cmp(mustDec(t, two, "-0.01")) != 0 {
		t.Fatalf("%s", r.Plain())
	}
	// DIV and MVR.
	three := goldenPic(t, 3, 0)
	q, rem, err := rpgops.Div(three, goldenNum(t, "12345"), goldenNum(t, "10"), false)
	if err != nil || q.Dec.Cmp(mustDec(t, three, "234")) != 0 {
		t.Fatalf("%s %v", q.Plain(), err)
	}
	m, err := rpgops.Mvr(three, rem)
	if err != nil || m.Dec.Cmp(mustDec(t, three, "5")) != 0 {
		t.Fatalf("%s %v", m.Plain(), err)
	}
	q, rem, _ = rpgops.Div(three, goldenNum(t, "-13"), goldenNum(t, "4"), false)
	m, _ = rpgops.Mvr(three, rem)
	if q.Dec.Cmp(mustDec(t, three, "-3")) != 0 || m.Dec.Cmp(mustDec(t, three, "-1")) != 0 {
		t.Fatalf("%s %s", q.Plain(), m.Plain())
	}
	// A zero divisor is an error and stores nothing.
	if _, _, err := rpgops.Div(three, goldenNum(t, "7"), goldenNum(t, "0"), false); !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("%v", err)
	}
}
