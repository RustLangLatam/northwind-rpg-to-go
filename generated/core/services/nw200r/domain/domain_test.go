package domain_test

import (
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw200r/domain"
	"milton_prism/pkg/rpgops"
)

func dec(t *testing.T, p cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, err := domain.Dec(p, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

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

// ---- decimal golden tests: the RPG numeric semantics of every field of the program ----

func TestGolden_FieldLimits(t *testing.T) {
	for _, c := range []struct {
		name string
		p    cobolnum.Pic
		max  string
	}{{"EMEMP# 5,0", domain.PicEmp, "99999"}, {"EMBDAT 8,0", domain.PicDate, "99999999"}, {"ENSEQ 3,0", domain.PicSeq, "999"}} {
		hi := dec(t, c.p, c.max)
		lo := dec(t, c.p, "-"+c.max)
		if hi.Plain() != c.max || lo.Plain() != "-"+c.max {
			t.Fatalf("%s: %s %s", c.name, hi.Plain(), lo.Plain())
		}
	}
	if dec(t, domain.PicEmp, "0").Plain() != "0" {
		t.Fatal("zero")
	}
}

func TestGolden_HighOrderTruncationOnStore(t *testing.T) {
	p3 := pic(t, 3, 0)
	r, err := rpgops.Add(p3, num(t, "999"), num(t, "1"), false)
	if err != nil || r.Plain() != "0" || !r.Overflow {
		t.Fatalf("999 ADD 1: %s overflow=%v err=%v", r.Plain(), r.Overflow, err)
	}
	n, err := domain.NextEmployeeNumber(dec(t, domain.PicEmp, "99999"))
	if err != nil || n.Plain() != "0" {
		t.Fatalf("EMEMP# ADD 1 at the limit: %s %v", n.Plain(), err)
	}
	n, err = domain.NextEmployeeNumber(dec(t, domain.PicEmp, "41"))
	if err != nil || n.Plain() != "42" {
		t.Fatalf("%s %v", n.Plain(), err)
	}
	s, err := domain.NoteSequence(10)
	if err != nil || s.Plain() != "100" {
		t.Fatalf("10 MULT 10: %s %v", s.Plain(), err)
	}
	r, err = rpgops.Mult(p3, num(t, "100"), num(t, "10"), false)
	if err != nil || r.Plain() != "0" || !r.Overflow {
		t.Fatalf("100 MULT 10 into 3,0: %s %v", r.Plain(), r.Overflow)
	}
}

func TestGolden_DecimalsDroppedOrRounded(t *testing.T) {
	p2 := pic(t, 7, 2)
	r, err := rpgops.ZAdd(p2, num(t, "12.349"), false)
	if err != nil || r.Plain() != "12.34" {
		t.Fatalf("%s %v", r.Plain(), err)
	}
	r, err = rpgops.ZAdd(p2, num(t, "-0.005"), true)
	if err != nil || r.Plain() != "-0.01" {
		t.Fatalf("(H): %s %v", r.Plain(), err)
	}
	r, err = rpgops.ZAdd(p2, num(t, "-0.005"), false)
	if err != nil || r.Plain() != "0.00" && r.Plain() != "0" {
		t.Fatalf("truncated: %s %v", r.Plain(), err)
	}
	r, err = rpgops.ZSub(p2, num(t, "5.5"), false)
	if err != nil || r.Plain() != "-5.50" {
		t.Fatalf("negative: %s %v", r.Plain(), err)
	}
}

func TestGolden_DivAndMvr(t *testing.T) {
	p3, p2 := pic(t, 3, 0), pic(t, 2, 0)
	q, rem, err := rpgops.Div(p3, num(t, "12345"), num(t, "10"), false)
	if err != nil || q.Plain() != "234" {
		t.Fatalf("%s %v", q.Plain(), err)
	}
	m, err := rpgops.Mvr(p2, rem)
	if err != nil || m.Plain() != "5" {
		t.Fatalf("MVR %s %v", m.Plain(), err)
	}
	q, rem, err = rpgops.Div(p3, num(t, "-13"), num(t, "4"), false)
	if err != nil || q.Plain() != "-3" {
		t.Fatalf("%s %v", q.Plain(), err)
	}
	if m, err = rpgops.Mvr(p2, rem); err != nil || m.Plain() != "-1" {
		t.Fatalf("MVR %s %v", m.Plain(), err)
	}
	if _, _, err = rpgops.Div(p3, num(t, "7"), num(t, "0"), false); !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("zero divisor: %v", err)
	}
}

// DATCHK's WYYYY DIV 4 with MVR into WR (2,0).
func TestGolden_LeapYearDivision(t *testing.T) {
	for _, c := range []struct {
		year string
		rem  string
	}{{"2000", "0"}, {"2001", "1"}, {"2002", "2"}, {"2003", "3"}, {"9999", "3"}, {"0", "0"}} {
		_, rem, err := rpgops.Div(pic(t, 4, 0), num(t, c.year), num(t, "4"), false)
		if err != nil {
			t.Fatal(err)
		}
		m, err := rpgops.Mvr(pic(t, 2, 0), rem)
		if err != nil || m.Plain() != c.rem {
			t.Fatalf("%s: %s %v", c.year, m.Plain(), err)
		}
	}
}

// ---- the date overlays and DATCHK ----

func TestDates_OverlaysBetweenFileAndScreen(t *testing.T) {
	for _, c := range []struct{ ymd, mdy string }{
		{"19481208", "12081948"}, {"20000229", "2292000"}, {"19991231", "12311999"}, {"0", "0"}, {"10101", "1010001"}, {"99999999", "99999999"},
	} {
		got, err := domain.FileToScreenDate(dec(t, domain.PicDate, c.ymd))
		if err != nil || got.Plain() != c.mdy {
			t.Fatalf("%s to screen: %s %v", c.ymd, got.Plain(), err)
		}
		back, err := domain.ScreenToFileDate(got)
		if err != nil || back.Plain() != c.ymd {
			t.Fatalf("%s back: %s %v", c.mdy, back.Plain(), err)
		}
	}
	if _, err := domain.FileToScreenDate(dec(t, domain.PicDate, "-19481208")); err != nil {
		t.Fatalf("a negative date still moves by the overlay: %v", err)
	}
}

func TestDates_DateInvalid(t *testing.T) {
	for _, c := range []struct {
		mdy string
		bad bool
	}{
		{"0", false}, {"1011999", false}, {"1012000", false}, {"12312000", false}, {"1002000", true}, {"13012000", true},
		{"322000", true}, {"1312000", false}, {"1322000", true}, {"2282001", false}, {"2292001", true}, {"2292000", false},
		{"2292004", false}, {"2291900", false}, {"2302000", true}, {"4302000", false}, {"4312000", true}, {"6312000", true},
		{"9312000", true}, {"11312000", true}, {"12312001", false},
	} {
		bad, err := domain.DateInvalid(dec(t, domain.PicDate, c.mdy))
		if err != nil || bad != c.bad {
			t.Fatalf("%s: invalid=%v err=%v", c.mdy, bad, err)
		}
	}
}

func TestMessages_AreFiftyCharactersAndTheTable(t *testing.T) {
	want := []string{"Employee not found", "Employee changed", "Employee number already used", "Employee added",
		"Employee deleted", "No employees found", "No more records", "Notes saved", "Name is required", "Date is not valid (MMDDYYYY)"}
	for i, w := range want {
		m := domain.Msg(i + 1)
		if len(m) != 50 || m[:len(w)] != w {
			t.Fatalf("MSG(%d) = %q", i+1, m)
		}
	}
	if domain.Msg(0) != "" || domain.Msg(11) != "" {
		t.Fatal("out of range")
	}
	if _, err := domain.Dec(domain.PicEmp, "abc"); err == nil {
		t.Fatal("a non-number is an error")
	}
	if n, err := domain.Int64(dec(t, domain.PicEmp, "-42")); err != nil || n != -42 {
		t.Fatal(n, err)
	}
}
