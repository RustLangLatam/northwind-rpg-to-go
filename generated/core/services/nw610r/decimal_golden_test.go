package nw610r_test

import (
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/pkg/rpgops"
)

func parse(t *testing.T, pic cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := pic.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func num(s string) cobolnum.Num { return cobolnum.MustNum(s) }

func plain(t *testing.T, r rpgops.Result, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return r.Plain()
}

// Every RPG numeric field of the contract: the value at its limits and a negative value.
func TestDecimalFieldsAtTheirLimits(t *testing.T) {
	fields := []struct {
		name string
		pic  cobolnum.Pic
		max  string
	}{
		{"S1ORD / D1ORD / OHORD# 7,0", domain.PicOrd, "9999999"},
		{"S1ODAT / D1ODAT / D1RDAT / D1SDAT 6,0", domain.PicDate6, "999999"},
		{"S1TOTL / D1TOT / D1TOTS 11,2", domain.PicMoney, "999999999.99"},
		{"L1LIN 3,0", domain.PicLine, "999"},
		{"L1PRD 5,0", domain.PicProduct, "99999"},
		{"L1QTY 5,0", domain.PicQty, "99999"},
		{"L1PRIC 9,2", domain.PicPrice, "9999999.99"},
		{"L1DISC 3,2", domain.PicDisc, "9.99"},
		{"D1FRT 7,2", domain.PicFreight, "99999.99"},
		{"WPCT 5,4", domain.PicPct, "9.9999"},
	}
	for _, f := range fields {
		if got := parse(t, f.pic, f.max).Plain(); got != f.max {
			t.Errorf("%s: limit %s stored as %s", f.name, f.max, got)
		}
		if got := parse(t, f.pic, "-"+f.max).Plain(); got != "-"+f.max {
			t.Errorf("%s: negative limit stored as %s", f.name, got)
		}
		zero := f.pic.Zero()
		if zero.Cmp(parse(t, f.pic, "0")) != 0 {
			t.Errorf("%s: zero", f.name)
		}
	}
}

func TestHighOrderTruncationOnStoreSetsOverflowWithoutError(t *testing.T) {
	r, err := rpgops.Add(domain.PicLine, num("999"), num("1"), false) // 999 ADD 1 into 3,0
	if err != nil || r.Plain() != "0" || !r.Overflow {
		t.Fatalf("999+1: %s overflow=%v err=%v", r.Plain(), r.Overflow, err)
	}
	r, err = rpgops.Add(domain.PicMoney, num("999999999.99"), num("0.01"), false) // ADD L1EXT D1TOT
	if err != nil || r.Plain() != "0.00" || !r.Overflow {
		t.Fatalf("D1TOT limit: %s overflow=%v err=%v", r.Plain(), r.Overflow, err)
	}
	r, err = rpgops.ZAdd(domain.PicOrd, num("12345678"), false) // Z-ADD into 7,0 keeps the low-order digits
	if err != nil || r.Plain() != "2345678" || !r.Overflow {
		t.Fatalf("Z-ADD: %s overflow=%v err=%v", r.Plain(), r.Overflow, err)
	}
}

func TestDecimalsBeyondTheFieldAreDroppedUnlessHalfAdjusted(t *testing.T) {
	r, err := rpgops.ZAdd(domain.PicMoney, num("12.349"), false)
	if got := plain(t, r, err); got != "12.34" {
		t.Fatalf("truncated: %s", got)
	}
	r, err = rpgops.ZAdd(domain.PicMoney, num("12.349"), true)
	if got := plain(t, r, err); got != "12.35" {
		t.Fatalf("half adjusted: %s", got)
	}
	r, err = rpgops.ZAdd(domain.PicMoney, num("-0.005"), true)
	if got := plain(t, r, err); got != "-0.01" {
		t.Fatalf("negative half adjust: %s", got)
	}
	r, err = rpgops.ZAdd(domain.PicMoney, num("-0.005"), false)
	if got := plain(t, r, err); got != "0.00" && got != "-0.00" {
		t.Fatalf("negative truncated: %s", got)
	}
}

func TestDivAndMvrAsTheDateConversionUsesThem(t *testing.T) {
	q, rem, err := rpgops.Div(domain.PicCY, num("12345"), num("10"), false) // 12345 DIV 10 into 3,0
	if err != nil || q.Plain() != "234" || !q.Overflow {
		t.Fatalf("12345 DIV 10: %s %v", q.Plain(), err)
	}
	m, err := rpgops.Mvr(domain.PicMD, rem)
	if err != nil || m.Plain() != "5" {
		t.Fatalf("MVR: %s %v", m.Plain(), err)
	}
	q, rem, err = rpgops.Div(domain.PicCY, num("-13"), num("4"), false)
	if err != nil || q.Plain() != "-3" {
		t.Fatalf("-13 DIV 4: %s %v", q.Plain(), err)
	}
	if m, err = rpgops.Mvr(domain.PicMD, rem); err != nil || m.Plain() != "-1" {
		t.Fatalf("-13 MVR: %s %v", m.Plain(), err)
	}
	// OHODAT 1991231 DIV 10000: WCYY 199, WMMDD 1231
	q, rem, err = rpgops.Div(domain.PicCY, num("1991231"), num("10000"), false)
	if err != nil || q.Plain() != "199" {
		t.Fatalf("CYY: %s %v", q.Plain(), err)
	}
	if m, err = rpgops.Mvr(domain.PicMD, rem); err != nil || m.Plain() != "1231" {
		t.Fatalf("MMDD: %s %v", m.Plain(), err)
	}
}

func TestZeroDivisorIsAnErrorAndLeavesTheResultAlone(t *testing.T) {
	q, rem, err := rpgops.Div(domain.PicCY, num("10"), num("0"), false)
	if !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("err %v", err)
	}
	if q.Plain() != "0" && q.Plain() != "" {
		t.Fatalf("quotient %q", q.Plain())
	}
	_ = rem
}

// The arithmetic of DSPORD: WGRS = ODPRIC * ODQTY, WPCT = 1 - ODDISC, L1EXT = WGRS * WPCT
// (no rounding), D1TOT = D1TOT + L1EXT.
func TestDspordExtendedPriceArithmetic(t *testing.T) {
	cases := []struct{ price, qty, disc, wgrs, wpct, ext string }{
		{"10.00", "3", "0.10", "30.00", "0.9000", "27.00"},
		{"5.55", "2", "0.00", "11.10", "1.0000", "11.10"},
		{"0.35", "10", "0.10", "3.50", "0.9000", "3.15"},                          // no rounding: 3.15, not 3.20
		{"9.99", "1", "0.33", "9.99", "0.6700", "6.69"},                           // 6.6933 truncated
		{"9999999.99", "99999", "0.00", "989999000.01", "1.0000", "989999000.01"}, // WGRS loses its high-order digits
		{"0.00", "0", "9.99", "0.00", "-8.9900", "0.00"},
	}
	one := num("1")
	for _, c := range cases {
		wgrs, err := rpgops.Mult(domain.PicMoney, parse(t, domain.PicPrice, c.price).Num(), parse(t, domain.PicQty, c.qty).Num(), false)
		if got := plain(t, wgrs, err); got != c.wgrs {
			t.Errorf("WGRS %v: %s, want %s", c, got, c.wgrs)
		}
		wpct, err := rpgops.Sub(domain.PicPct, one, parse(t, domain.PicDisc, c.disc).Num(), false)
		if got := plain(t, wpct, err); got != c.wpct {
			t.Errorf("WPCT %v: %s, want %s", c, got, c.wpct)
		}
		ext, err := rpgops.Mult(domain.PicMoney, wgrs.Num(), wpct.Num(), false)
		if got := plain(t, ext, err); got != c.ext {
			t.Errorf("L1EXT %v: %s, want %s", c, got, c.ext)
		}
	}
}

// The arithmetic of NW620R: WNET = ODPRIC * WPCT rounded (H), WEXT = WNET * ODQTY.
func TestNw620rNetPriceArithmetic(t *testing.T) {
	wnet, err := rpgops.Mult(domain.PicNet, parse(t, domain.PicPrice, "0.35").Num(), parse(t, domain.PicPct, "0.9").Num(), true)
	if got := plain(t, wnet, err); got != "0.32" {
		t.Fatalf("WNET %s", got)
	}
	wnet, err = rpgops.Mult(domain.PicNet, parse(t, domain.PicPrice, "-0.35").Num(), parse(t, domain.PicPct, "0.9").Num(), true)
	if got := plain(t, wnet, err); got != "-0.32" {
		t.Fatalf("negative WNET %s", got)
	}
	wext, err := rpgops.Mult(domain.PicMoney, wnet.Num(), parse(t, domain.PicQty, "10").Num(), false)
	if got := plain(t, wext, err); got != "-3.20" {
		t.Fatalf("WEXT %s", got)
	}
	tot, err := rpgops.Add(domain.PicMoney, parse(t, domain.PicMoney, "100.10").Num(), parse(t, domain.PicFreight, "12.50").Num(), false)
	if got := plain(t, tot, err); got != "112.60" { // WTOT = WSUB + OHFRT
		t.Fatalf("WTOT %s", got)
	}
}
