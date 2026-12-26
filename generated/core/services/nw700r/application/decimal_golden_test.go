package application

import (
	"errors"
	"testing"
	"time"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/pkg/rpgops"
)

// Decimal golden tests for the numeric fields of NW700R: CNTRY and TOTAL (5,0), PAGE
// (4,0) and UDATE (6,0). Every value is an exact decimal string.

func dec(t *testing.T, digits, scale int, s string) cobolnum.Dec {
	t.Helper()
	pic, err := rpgops.NewPic(digits, scale)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := pic.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func newTestProgram(t *testing.T) *program {
	t.Helper()
	p, err := newProgram(time.Date(2026, time.December, 25, 0, 0, 0, 0, time.UTC), nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCountersAddOneAndTruncateHighOrderDigits(t *testing.T) {
	p := newTestProgram(t)
	p.cntry, p.total = dec(t, 5, 0, "99998"), dec(t, 5, 0, "0")
	if err := p.countRecord(); err != nil {
		t.Fatal(err)
	}
	if p.cntry.Plain() != "99999" || p.total.Plain() != "1" {
		t.Fatalf("cntry %s total %s", p.cntry.Plain(), p.total.Plain())
	}
	// 99999 ADD 1 into a 5,0 field stores 00000: no error, the high-order digit is lost.
	if err := p.countRecord(); err != nil {
		t.Fatal(err)
	}
	if p.cntry.Cmp(dec(t, 5, 0, "0")) != 0 || p.total.Cmp(dec(t, 5, 0, "2")) != 0 {
		t.Fatalf("cntry %s total %s", p.cntry.Plain(), p.total.Plain())
	}
	r, err := rpgops.Add(p.picCount, dec(t, 5, 0, "99999").Num(), p.one.Num(), false)
	if err != nil || !r.Overflow || r.Dec.Plain() != "0" {
		t.Fatalf("overflow %v err %v value %s", r.Overflow, err, r.Dec.Plain())
	}
}

func TestZeroSuppressedEditsAtZeroAndTheLimit(t *testing.T) {
	for _, c := range []struct{ digits, value, want string }{
		{"5", "0", "     "}, {"5", "7", "    7"}, {"5", "12345", "12345"}, {"5", "99999", "99999"},
		{"5", "-3", "    3"}, // Z drops the sign: a count is never negative here
		{"4", "0", "    "}, {"4", "9999", "9999"},
	} {
		digits := 5
		if c.digits == "4" {
			digits = 4
		}
		got, err := rpgops.EditC(dec(t, digits, 0, c.value), 'Z')
		if err != nil || got != c.want {
			t.Errorf("Z of %s in %d,0 = %q (%v), want %q", c.value, digits, got, err, c.want)
		}
	}
}

func TestUdateEditCodeYAtZeroAndTheLimit(t *testing.T) {
	for _, c := range []struct{ value, want string }{{"0", " 0/00/00"}, {"123199", "12/31/99"}, {"10100", " 1/01/00"}, {"999999", "99/99/99"}} {
		got, err := rpgops.EditC(dec(t, 6, 0, c.value), 'Y')
		if err != nil || got != c.want {
			t.Errorf("Y of %s = %q (%v), want %q", c.value, got, err, c.want)
		}
	}
}

func TestPageWrapsAtTheFieldLimit(t *testing.T) {
	p := newTestProgram(t)
	p.page = dec(t, 4, 0, "9999")
	if err := p.headings(); err != nil {
		t.Fatal(err)
	}
	if p.page.Cmp(dec(t, 4, 0, "0")) != 0 {
		t.Fatalf("page %s", p.page.Plain())
	}
	if line := p.printer.Records()[0].Text; line[76:80] != "    " {
		t.Fatalf("page text %q", line[76:80])
	}
}

func TestBlankAfterResetsTheCountryCount(t *testing.T) {
	p := newTestProgram(t)
	p.cntry = dec(t, 5, 0, "42")
	if err := p.totalLevel1(); err != nil {
		t.Fatal(err)
	}
	if p.cntry.Cmp(dec(t, 5, 0, "0")) != 0 {
		t.Fatalf("cntry %s", p.cntry.Plain())
	}
	if line := p.printer.Records()[1].Text; line[35:40] != "   42" {
		t.Fatalf("count text %q", line[35:40])
	}
}

func TestDecimalOperationsOfTheRPGPort(t *testing.T) {
	pic3, _ := rpgops.NewPic(3, 0)
	pic22, _ := rpgops.NewPic(5, 2)
	// 999 ADD 1 into 3,0: 000 with Overflow.
	r, err := rpgops.Add(pic3, dec(t, 3, 0, "999").Num(), dec(t, 3, 0, "1").Num(), false)
	if err != nil || !r.Overflow || r.Plain() != "0" {
		t.Fatalf("add: %v %v %s", err, r.Overflow, r.Plain())
	}
	// 12.349 into 2 decimals: truncated 12.34, half adjusted 12.35.
	src := dec(t, 5, 3, "12.349")
	if r, _ := rpgops.ZAdd(pic22, src.Num(), false); r.Plain() != "12.34" {
		t.Fatalf("truncate %s", r.Plain())
	}
	if r, _ := rpgops.ZAdd(pic22, src.Num(), true); r.Plain() != "12.35" {
		t.Fatalf("half adjust %s", r.Plain())
	}
	// -0.005 half adjusted to 2 decimals is -0.01.
	if r, _ := rpgops.ZAdd(pic22, dec(t, 4, 3, "-0.005").Num(), true); r.Plain() != "-0.01" {
		t.Fatalf("negative half adjust %s", r.Plain())
	}
	// 12345 DIV 10 into 3,0 stores 234 (high-order truncation); MVR is 5.
	q, rem, err := rpgops.Div(pic3, dec(t, 5, 0, "12345").Num(), dec(t, 2, 0, "10").Num(), false)
	if err != nil || q.Plain() != "234" {
		t.Fatalf("div %v %s", err, q.Plain())
	}
	if m, err := rpgops.Mvr(pic3, rem); err != nil || m.Plain() != "5" {
		t.Fatalf("mvr %v %s", err, m.Plain())
	}
	// -13 DIV 4 is -3, MVR -1.
	q, rem, err = rpgops.Div(pic3, dec(t, 2, 0, "-13").Num(), dec(t, 1, 0, "4").Num(), false)
	if err != nil || q.Plain() != "-3" {
		t.Fatalf("div neg %v %s", err, q.Plain())
	}
	if m, _ := rpgops.Mvr(pic3, rem); m.Plain() != "-1" {
		t.Fatalf("mvr neg %s", m.Plain())
	}
	// A zero divisor is ErrDivideByZero.
	if _, _, err := rpgops.Div(pic3, dec(t, 1, 0, "7").Num(), dec(t, 1, 0, "0").Num(), false); !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("zero divisor: %v", err)
	}
}
