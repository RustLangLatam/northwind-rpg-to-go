package nw100r_test

import (
	"errors"
	"testing"
	"time"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw100r/domain"
	"milton_prism/pkg/rpgops"
)

// The numeric fields of NW100R are the 6,0 dates CMCRDT, CMCHDT, D1CRDT and D1CHDT (MMDDYY)
// and the page counters RRN (4,0) and POS (3,0). Every operation the program applies to them,
// and the RPG store rules it relies on, are asserted here in exact decimal strings.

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

func dec(t *testing.T, p cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func wantDec(t *testing.T, what string, got cobolnum.Dec, want string) {
	t.Helper()
	w, _, err := got.Pic().ParseDec(want, cobolnum.Truncation)
	if err != nil || got.Cmp(w) != 0 {
		t.Fatalf("%s: %s want %s (%v)", what, got.Plain(), want, err)
	}
}

func TestDecimal_DateFieldLimits(t *testing.T) {
	p := domain.DatePic()
	if p.Digits != 6 || p.Scale != 0 || !p.Signed {
		t.Fatalf("%+v", p)
	}
	wantDec(t, "upper limit", dec(t, p, "999999"), "999999")
	wantDec(t, "lower limit", dec(t, p, "-999999"), "-999999")
	wantDec(t, "zero", domain.ZeroDate(), "0")
	d, err := domain.ParseDate("010100")
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "leading zeros are not stored", d, "10100")
}

func TestDecimal_ZAddMovesAFieldOfTheSamePicture(t *testing.T) {
	p := domain.DatePic()
	r, err := rpgops.ZAdd(p, dec(t, p, "123199").Num(), false)
	if err != nil || r.Overflow {
		t.Fatal(err)
	}
	wantDec(t, "Z-ADD CMCRDT D1CRDT", r.Dec, "123199")
	r, err = rpgops.ZAdd(p, dec(t, p, "-999999").Num(), false)
	if err != nil || r.Overflow {
		t.Fatal(err)
	}
	wantDec(t, "Z-ADD at the negative limit", r.Dec, "-999999")
}

func TestDecimal_HighOrderTruncationOnStore(t *testing.T) {
	p := domain.DatePic()
	r, err := rpgops.Add(p, dec(t, p, "999999").Num(), num(t, "1"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "999999 ADD 1 into 6,0", r.Dec, "0")
	if !r.Overflow {
		t.Fatal("Overflow is set, with no error")
	}
	p3 := pic(t, 3, 0)
	r, err = rpgops.Add(p3, num(t, "999"), num(t, "1"), false)
	if err != nil || !r.Overflow {
		t.Fatal(err)
	}
	wantDec(t, "999 ADD 1 into 3,0", r.Dec, "0")
	r, err = rpgops.Sub(p3, num(t, "-999"), num(t, "1"), false)
	if err != nil || !r.Overflow {
		t.Fatal(err)
	}
	wantDec(t, "-999 SUB 1 into 3,0", r.Dec, "0")
	p4 := pic(t, 4, 0)
	r, err = rpgops.Add(p4, num(t, "499"), num(t, "1"), false)
	if err != nil || r.Overflow {
		t.Fatal(err)
	}
	wantDec(t, "RRN reaches SFLSIZ", r.Dec, "500")
}

func TestDecimal_DecimalsBeyondTheFieldAreDroppedOrRounded(t *testing.T) {
	p := pic(t, 7, 2)
	r, err := rpgops.ZAdd(p, num(t, "12.349"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "12.349 into 2 decimals", r.Dec, "12.34")
	r, err = rpgops.ZAdd(p, num(t, "12.349"), true)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "12.349 (H)", r.Dec, "12.35")
	r, err = rpgops.ZAdd(p, num(t, "-0.005"), true)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "-0.005 (H)", r.Dec, "-0.01")
	r, err = rpgops.ZAdd(p, num(t, "-0.005"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "-0.005 without (H)", r.Dec, "0")
}

func TestDecimal_DivAndMvr(t *testing.T) {
	p := pic(t, 3, 0)
	q, rem, err := rpgops.Div(p, num(t, "12345"), num(t, "10"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "12345 DIV 10 into 3,0", q.Dec, "234")
	m, err := rpgops.Mvr(p, rem)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "MVR", m.Dec, "5")
	q, rem, err = rpgops.Div(p, num(t, "-13"), num(t, "4"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "-13 DIV 4", q.Dec, "-3")
	m, err = rpgops.Mvr(p, rem)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "-13 MVR", m.Dec, "-1")
}

func TestDecimal_ZeroDivisorLeavesTheResultUnchanged(t *testing.T) {
	p := pic(t, 3, 0)
	before := dec(t, p, "77")
	_, _, err := rpgops.Div(p, num(t, "5"), num(t, "0"), false)
	if !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("%v", err)
	}
	wantDec(t, "the result field", before, "77")
}

func TestDecimal_MultAndSubAtTheLimit(t *testing.T) {
	p := pic(t, 11, 2)
	r, err := rpgops.Mult(p, num(t, "99999999.99"), num(t, "1.00"), false)
	if err != nil || r.Overflow {
		t.Fatal(err)
	}
	wantDec(t, "MULT", r.Dec, "99999999.99")
	r, err = rpgops.Sub(pic(t, 5, 4), num(t, "1"), num(t, "0.25"), false)
	if err != nil {
		t.Fatal(err)
	}
	wantDec(t, "1 SUB .25", r.Dec, "0.75")
}

func TestDecimal_MoveUdateIntoTheDateField(t *testing.T) {
	loc := time.FixedZone("test", 0)
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(1999, 12, 31, 0, 0, 0, 0, loc), "123199"},
		{time.Date(2000, 1, 1, 0, 0, 0, 0, loc), "10100"},
		{time.Date(2000, 12, 31, 0, 0, 0, 0, loc), "123100"},
		{time.Date(2099, 1, 9, 0, 0, 0, 0, loc), "10999"},
	} {
		d, err := domain.Udate(c.at)
		if err != nil {
			t.Fatal(err)
		}
		wantDec(t, c.at.Format("2006-01-02"), d, c.want)
	}
}

func TestDecimal_MoveNNKeepsTheRightmostDigits(t *testing.T) {
	long, err := rpgops.NewNumeric(8, 0, "12345678")
	if err != nil {
		t.Fatal(err)
	}
	short, err := rpgops.NewNumeric(6, 0, "0")
	if err != nil {
		t.Fatal(err)
	}
	if got := rpgops.MoveNN(short, long, false).String(); got != "345678" {
		t.Fatalf("%s", got)
	}
}
