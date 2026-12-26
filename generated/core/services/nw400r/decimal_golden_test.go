package nw400r

import (
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/pkg/rpgops"
)

// The numeric fields of NW400R: PMPRIC/S1PRIC/D1PRIC 9,2; PMPRD#, PMSUP#, PMSTCK, PMONOR,
// PMROLV, D1xxx 5,0; PMCATG/D1CATG 3,0; RRN 4,0; NXTPRD 5,0.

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

func zadd(t *testing.T, p cobolnum.Pic, s string, half bool) rpgops.Result {
	t.Helper()
	r, err := rpgops.ZAdd(p, num(t, s), half)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func same(t *testing.T, got cobolnum.Dec, want string) {
	t.Helper()
	w, _, err := (cobolnum.Pic{Digits: got.Pic().Digits, Scale: got.Pic().Scale, Signed: true}).ParseDec(want, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cmp(w) != 0 {
		t.Fatalf("got %s, want %s", got.Plain(), want)
	}
}

func TestPriceFieldLimitsAndTruncation(t *testing.T) { // Z-ADD PMPRIC S1PRIC / D1PRIC -> PMPRIC
	p := pic(t, 9, 2)
	for _, c := range []struct {
		in, want string
		half     bool
		over     bool
	}{
		{"9999999.99", "9999999.99", false, false},
		{"-9999999.99", "-9999999.99", false, false},
		{"0", "0.00", false, false},
		{"12.349", "12.34", false, false}, // decimals beyond the field are dropped without (H)
		{"12.345", "12.35", true, false},  // rounded half away from zero with (H)
		{"-0.005", "-0.01", true, false},  // ... also for negatives
		{"-12.349", "-12.34", false, false},
		{"10000000.00", "0.00", false, true}, // high-order digit lost, no error
		{"10000001.50", "1.50", false, true},
	} {
		r := zadd(t, p, c.in, c.half)
		same(t, r.Dec, c.want)
		if r.Overflow != c.over {
			t.Fatalf("%s: overflow %v, want %v", c.in, r.Overflow, c.over)
		}
	}
}

func TestIntegerFieldsLimits(t *testing.T) {
	for _, c := range []struct {
		digits   int
		in, want string
		over     bool
	}{
		{5, "99999", "99999", false}, {5, "-99999", "-99999", false}, {5, "100000", "0", true},
		{3, "999", "999", false}, {3, "1000", "0", true}, {3, "-7", "-7", false},
	} {
		r := zadd(t, pic(t, c.digits, 0), c.in, false)
		same(t, r.Dec, c.want)
		if r.Overflow != c.over {
			t.Fatalf("%d,0 %s: overflow %v", c.digits, c.in, r.Overflow)
		}
	}
}

func TestNextProductNumberAddOne(t *testing.T) { // NXTPRD ADD 1 NXTPRD (5,0) and ADD 1 RRN (4,0)
	nx := pic(t, 5, 0)
	r, err := rpgops.Add(nx, num(t, "41"), num(t, "1"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, r.Dec, "42")
	r, err = rpgops.Add(nx, num(t, "99999"), num(t, "1"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, r.Dec, "0") // 99999 ADD 1 stores 00000
	if !r.Overflow {
		t.Fatal("overflow not reported")
	}
	rrn := pic(t, 4, 0)
	r, err = rpgops.Add(rrn, num(t, "9999"), num(t, "1"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, r.Dec, "0")
	if !r.Overflow {
		t.Fatal("overflow not reported")
	}
}

func TestDivAndMvr(t *testing.T) {
	p := pic(t, 3, 0)
	q, rem, err := rpgops.Div(p, num(t, "12345"), num(t, "10"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, q.Dec, "234")
	m, err := rpgops.Mvr(pic(t, 3, 0), rem)
	if err != nil {
		t.Fatal(err)
	}
	same(t, m.Dec, "5")
	q, rem, err = rpgops.Div(p, num(t, "-13"), num(t, "4"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, q.Dec, "-3")
	m, err = rpgops.Mvr(pic(t, 3, 0), rem)
	if err != nil {
		t.Fatal(err)
	}
	same(t, m.Dec, "-1")
}

func TestZeroDivisor(t *testing.T) {
	_, _, err := rpgops.Div(pic(t, 5, 0), num(t, "7"), num(t, "0"), false)
	if !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("err %v", err)
	}
}

func TestAddSubMultOnPrice(t *testing.T) {
	p := pic(t, 9, 2)
	a, err := rpgops.Add(p, num(t, "12.35"), num(t, "0.65"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, a.Dec, "13.00")
	s, err := rpgops.Sub(p, num(t, "0.01"), num(t, "0.02"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, s.Dec, "-0.01")
	m, err := rpgops.Mult(p, num(t, "1.005"), num(t, "3"), true)
	if err != nil {
		t.Fatal(err)
	}
	same(t, m.Dec, "3.02")
	mt, err := rpgops.Mult(p, num(t, "1.005"), num(t, "3"), false)
	if err != nil {
		t.Fatal(err)
	}
	same(t, mt.Dec, "3.01")
}
