package application

import (
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw620r/domain"
	"milton_prism/pkg/rpgops"
)

func pic(t *testing.T, digits, scale int) cobolnum.Pic {
	t.Helper()
	p, err := rpgops.NewPic(digits, scale)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func numOf(t *testing.T, s string) cobolnum.Num {
	t.Helper()
	n, err := cobolnum.ParseNum(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func wantDec(t *testing.T, got cobolnum.Dec, p cobolnum.Pic, want string) {
	t.Helper()
	w, _, err := p.ParseDec(want, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cmp(w) != 0 {
		t.Fatalf("got %s, want %s", got.Plain(), want)
	}
}

// PORD 7,0: the field's limits.
func TestGolden_PORDLimits(t *testing.T) {
	p := picOrder
	for _, s := range []string{"9999999", "-9999999", "0", "1"} {
		d, over, err := p.ParseDec(s, cobolnum.Truncation)
		if err != nil || over {
			t.Fatalf("%s: %v %v", s, over, err)
		}
		wantDec(t, d, p, s)
	}
	// ADD 1 to the largest value loses the high-order digit
	r, err := rpgops.Add(p, numOf(t, "9999999"), numOf(t, "1"), false)
	if err != nil || !r.Overflow {
		t.Fatalf("overflow %v %v", r.Overflow, err)
	}
	wantDec(t, r.Dec, p, "0")
}

func TestGolden_HighOrderTruncationOnStore(t *testing.T) {
	p := pic(t, 3, 0)
	r, err := rpgops.Add(p, numOf(t, "999"), numOf(t, "1"), false)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Overflow {
		t.Fatal("Overflow must be set")
	}
	wantDec(t, r.Dec, p, "000")
}

func TestGolden_DecimalsDroppedAndHalfAdjusted(t *testing.T) {
	p := pic(t, 5, 2)
	r, err := rpgops.ZAdd(p, numOf(t, "12.349"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, r.Dec, p, "12.34")
	r, err = rpgops.ZAdd(p, numOf(t, "-0.005"), true)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, r.Dec, p, "-0.01")
	r, err = rpgops.ZAdd(p, numOf(t, "-0.005"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, r.Dec, p, "0.00")
	r, err = rpgops.ZAdd(p, numOf(t, "-12.50"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, r.Dec, p, "-12.50")
}

func TestGolden_DivAndMvr(t *testing.T) {
	p3 := pic(t, 3, 0)
	q, rem, err := rpgops.Div(p3, numOf(t, "12345"), numOf(t, "10"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, q.Dec, p3, "234")
	m, err := rpgops.Mvr(p3, rem)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, m.Dec, p3, "5")

	q, rem, err = rpgops.Div(p3, numOf(t, "-13"), numOf(t, "4"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, q.Dec, p3, "-3")
	m, err = rpgops.Mvr(p3, rem)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, m.Dec, p3, "-1")
}

func TestGolden_DivideByZero(t *testing.T) {
	p3 := pic(t, 3, 0)
	_, _, err := rpgops.Div(p3, numOf(t, "7"), numOf(t, "0"), false)
	if !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("got %v", err)
	}
}

// WCYY 3,0 / WMMDD 4,0 / WYY 2,0 / WDATE 6,0: the CYYMMDD to MMDDYY conversion.
func TestGolden_InvoiceDateFields(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"9999999", "123199"}, // WCYY 999 -> WYY 99 (999-100 = 899 loses a digit), WMMDD 9999
		{"0000000", "0"},
		{"1991231", "123199"},
		{"1000229", "022900"},
	} {
		got, err := invoiceDate(mustDec(picOrder, tc.in))
		if err != nil {
			t.Fatal(err)
		}
		if tc.in == "9999999" {
			// WYY is 2,0: 899 stores 99; WMMDD 9999 * 100 + 99 into 6,0 keeps 999999 -> 999 99 (low-order six digits)
			wantDec(t, got, picWDATE, "999999")
			continue
		}
		wantDec(t, got, picWDATE, tc.want)
	}
}

// WPCT 5,4 = 1 - ODDISC; WNET 9,2 = ODPRIC * WPCT (H); WEXT 11,2 = WNET * ODQTY.
func TestGolden_LineExtension(t *testing.T) {
	mk := func(price, disc, qty string) domain.OrderLine {
		return domain.OrderLine{
			Price: mustDec(pic(t, 9, 2), price), Discount: mustDec(pic(t, 3, 2), disc), Quantity: mustDec(pic(t, 5, 0), qty),
		}
	}
	for _, tc := range []struct{ price, disc, qty, want string }{
		{"10.00", "0.15", "3", "25.50"},
		{"19.99", "0.05", "7", "132.93"},                // 18.9905 rounds to 18.99
		{"0.10", "0.05", "100", "10.00"},                // 0.095 rounds half up to 0.10
		{"0.00", "0.00", "99999", "0.00"},               // zero price
		{"10.00", "0.99", "1", "0.10"},                  // 1 - .99 = .01
		{"10.00", "1.00", "5", "0.00"},                  // discount of 1.00 leaves nothing
		{"9999999.99", "0.00", "99999", "989999000.01"}, // high-order digits of WEXT are lost
		{"5.00", "0.00", "0", "0.00"},
	} {
		got, err := lineExtension(mk(tc.price, tc.disc, tc.qty))
		if err != nil {
			t.Fatal(err)
		}
		wantDec(t, got, picWEXT, tc.want)
	}
}

func TestGolden_NegativeFreightInTotal(t *testing.T) {
	r, err := rpgops.Add(picWTOT, numOf(t, "100.00"), numOf(t, "-12.50"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, r.Dec, picWTOT, "87.50")
	// WSUB 11,2 at its limit: ADD 0.01 wraps to zero
	r, err = rpgops.Add(picWSUB, numOf(t, "999999999.99"), numOf(t, "0.01"), false)
	if err != nil || !r.Overflow {
		t.Fatalf("%v %v", r.Overflow, err)
	}
	wantDec(t, r.Dec, picWSUB, "0.00")
}

func TestGolden_EditCodesAtZeroNegativeAndLimit(t *testing.T) {
	check := func(v cobolnum.Dec, code byte, want string) {
		t.Helper()
		got, err := rpgops.EditC(v, code)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("code %c of %s: %q, want %q", code, v.Plain(), got, want)
		}
	}
	amount := pic(t, 11, 2)
	check(mustDec(amount, "0"), '1', "           .00")
	check(mustDec(amount, "-5.25"), '1', "          5.25")
	check(mustDec(amount, "999999999.99"), '1', "999,999,999.99")
	disc := pic(t, 3, 2)
	check(mustDec(disc, "0"), '3', " .00")
	check(mustDec(disc, "9.99"), '3', "9.99")
	check(mustDec(pic(t, 5, 0), "0"), '1', "     0")
	check(mustDec(pic(t, 5, 0), "99999"), '1', "99,999")
	check(mustDec(pic(t, 7, 0), "0"), 'Z', "       ")
	check(mustDec(pic(t, 7, 0), "9999999"), 'Z', "9999999")
	check(mustDec(picWDATE, "0"), 'Y', " 0/00/00")
	check(mustDec(picWDATE, "123199"), 'Y', "12/31/99")
	check(mustDec(picPage, "1"), 'Z', "   1")
}
