package nw300r

import (
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw300r/domain"
	"milton_prism/pkg/rpgops"
)

// Golden tests of the RPG numeric semantics of the program's fields: SMSUP# and WSUP
// (5P 0, *LIKE DEFINE) and the arithmetic of ADDREC (ADD 1 WSUP). Exact decimal strings only.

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

func TestGolden_SupplierNumberLimits(t *testing.T) {
	p := pic(t, 5, 0)
	if p != domain.SupPic {
		t.Fatalf("the picture of SMSUP# is %+v", domain.SupPic)
	}
	for _, s := range []string{"99999", "-99999", "0", "1"} {
		d, over, err := p.ParseDec(s, cobolnum.Truncation)
		if err != nil || over || d.Plain() != s {
			t.Fatalf("%s: %q over=%v err=%v", s, d.Plain(), over, err)
		}
	}
	d, over, err := p.ParseDec("100000", cobolnum.Truncation) // the high-order digit is lost
	if err != nil || !over || d.Plain() != "0" {
		t.Fatalf("100000: %q over=%v err=%v", d.Plain(), over, err)
	}
}

func TestGolden_AddOneToWsup(t *testing.T) {
	p := pic(t, 5, 0)
	one := dec(t, p, "1")
	for _, tc := range []struct {
		a, want string
		over    bool
	}{
		{"0", "1", false}, {"41", "42", false}, {"99998", "99999", false},
		{"99999", "0", true}, // 99999 ADD 1 stores 00000, the host sets no error
		{"-1", "0", false}, {"-99999", "-99998", false},
	} {
		r, err := rpgops.Add(p, dec(t, p, tc.a).Num(), one.Num(), false)
		if err != nil || r.Plain() != tc.want || r.Overflow != tc.over {
			t.Fatalf("%s + 1: %q overflow=%v err=%v", tc.a, r.Plain(), r.Overflow, err)
		}
	}
	z, err := rpgops.ZAdd(p, one.Num(), false) // Z-ADD 1 WSUP
	if err != nil || z.Plain() != "1" || z.Overflow {
		t.Fatalf("Z-ADD: %q %v", z.Plain(), err)
	}
}

func TestGolden_DecimalsDroppedAndHalfAdjust(t *testing.T) {
	p2 := pic(t, 7, 2)
	src := pic(t, 9, 3)
	for _, tc := range []struct {
		in, trunc, half string
	}{
		{"12.349", "12.34", "12.35"},
		{"-12.349", "-12.34", "-12.35"},
		{"-0.005", "0.00", "-0.01"},
		{"0.005", "0.00", "0.01"},
		{"99999.994", "99999.99", "99999.99"},
		{"99999.995", "99999.99", "0.00"}, // the carry out of the field is lost
	} {
		v := dec(t, src, tc.in)
		z := dec(t, p2, "0")
		r, err := rpgops.Add(p2, z.Num(), v.Num(), false)
		if err != nil || r.Plain() != tc.trunc {
			t.Fatalf("%s: truncated %q (%v)", tc.in, r.Plain(), err)
		}
		h, err := rpgops.Add(p2, z.Num(), v.Num(), true)
		if err != nil || h.Plain() != tc.half {
			t.Fatalf("%s: half adjusted %q (%v)", tc.in, h.Plain(), err)
		}
	}
}

func TestGolden_DivMvrAndZeroDivisor(t *testing.T) {
	p3 := pic(t, 3, 0)
	p9 := pic(t, 9, 0)
	for _, tc := range []struct{ a, b, q, r string }{
		{"12345", "10", "234", "5"},
		{"-13", "4", "-3", "-1"},
		{"13", "-4", "-3", "1"},
		{"7", "7", "1", "0"},
	} {
		q, rem, err := rpgops.Div(p3, dec(t, p9, tc.a).Num(), dec(t, p9, tc.b).Num(), false)
		if err != nil || q.Plain() != tc.q {
			t.Fatalf("%s DIV %s: %q %v", tc.a, tc.b, q.Plain(), err)
		}
		m, err := rpgops.Mvr(p3, rem)
		if err != nil || m.Plain() != tc.r {
			t.Fatalf("%s MVR %s: %q %v", tc.a, tc.b, m.Plain(), err)
		}
	}
	_, _, err := rpgops.Div(p3, dec(t, p9, "5").Num(), dec(t, p9, "0").Num(), false)
	if !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("zero divisor: %v", err)
	}
}

func TestGolden_SupplierNumbersCompareAsNumbers(t *testing.T) {
	p := pic(t, 5, 0)
	a, b := dec(t, p, "9"), dec(t, p, "10")
	if a.Cmp(b) >= 0 || b.Cmp(a) <= 0 || a.Cmp(dec(t, p, "9")) != 0 {
		t.Fatal("numeric comparison")
	}
}
