package nw600r_test

import (
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw600r/domain"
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

func parse(t *testing.T, p cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func num(t *testing.T, s string) cobolnum.Num {
	t.Helper()
	n, err := cobolnum.ParseNum(s)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Every numeric field of the contract at its limits: the widest value stores unchanged and
// one digit more loses its high-order digit, as RPG does.
func TestGolden_FieldLimits(t *testing.T) {
	fields := []struct {
		name          string
		digits, scale int
		max, over     string
	}{
		{"H1ORD / NXTORD / WORD", 7, 0, "9999999", "10000000"},
		{"H1EMP / LPRDnn / LQTYnn / WPRD", 5, 0, "99999", "100000"},
		{"H1ODAT / H1RDAT / WMDY6 / OHENTD", 6, 0, "999999", "1000000"},
		{"H1FRT / LPRCnn / L0FRT", 7, 2, "99999.99", "100000.00"},
		{"LDSCnn", 2, 0, "99", "100"},
		{"LEXTnn", 9, 2, "9999999.99", "10000000.00"},
		{"L0TOT / WTOT / WGRS", 11, 2, "999999999.99", "1000000000.00"},
		{"WDAMT", 13, 2, "99999999999.99", "100000000000.00"},
		{"ODLIN# / WLIN", 3, 0, "999", "1000"},
		{"ODDISC", 3, 2, "9.99", "10.00"},
		{"WCYMD / OHODAT", 7, 0, "9999999", "10000000"},
	}
	for _, f := range fields {
		p := pic(t, f.digits, f.scale)
		got, err := rpgops.ZAdd(p, num(t, f.max), false)
		if err != nil || got.Plain() != f.max || got.Overflow {
			t.Errorf("%s: %s -> %s overflow %v (%v)", f.name, f.max, got.Plain(), got.Overflow, err)
		}
		neg, err := rpgops.ZAdd(p, num(t, "-"+f.max), false)
		if err != nil || neg.Plain() != "-"+f.max {
			t.Errorf("%s: negative limit %s (%v)", f.name, neg.Plain(), err)
		}
		lost, err := rpgops.ZAdd(p, num(t, f.over), false)
		if err != nil || !lost.Overflow {
			t.Errorf("%s: %s must lose its high-order digit (%v)", f.name, f.over, err)
		}
	}
}

func TestGolden_AddTruncatesHighOrderDigits(t *testing.T) {
	p := pic(t, 3, 0)
	r, err := rpgops.Add(p, num(t, "999"), num(t, "1"), false)
	if err != nil || r.Plain() != "0" || !r.Overflow {
		t.Fatalf("999 ADD 1: %s overflow %v (%v)", r.Plain(), r.Overflow, err)
	}
	// WLIN ADD 1 at line 999 of the 3,0 field, as WRTORD counts the lines.
	var c domain.Calc
	w := c.Add(domain.PicLine, c.Dec(domain.PicLine, "999"), c.Lit("1"), false)
	if c.Err != nil || w.Plain() != "0" {
		t.Fatalf("WLIN %s (%v)", w.Plain(), c.Err)
	}
}

func TestGolden_DecimalsBeyondTheFieldAreDroppedOrRounded(t *testing.T) {
	p := pic(t, 7, 2)
	r, err := rpgops.ZAdd(p, num(t, "12.349"), false)
	if err != nil || r.Plain() != "12.34" {
		t.Fatalf("12.349 truncated: %s (%v)", r.Plain(), err)
	}
	r, err = rpgops.ZAdd(p, num(t, "12.349"), true)
	if err != nil || r.Plain() != "12.35" {
		t.Fatalf("12.349 half adjusted: %s (%v)", r.Plain(), err)
	}
	r, err = rpgops.ZAdd(p, num(t, "-0.005"), true)
	if err != nil || r.Plain() != "-0.01" {
		t.Fatalf("-0.005 half adjusted: %s (%v)", r.Plain(), err)
	}
	r, err = rpgops.ZAdd(p, num(t, "-0.005"), false)
	if err != nil || r.Plain() != "0.00" {
		t.Fatalf("-0.005 truncated: %s (%v)", r.Plain(), err)
	}
}

func TestGolden_DivAndMvr(t *testing.T) {
	p := pic(t, 3, 0)
	q, rem, err := rpgops.Div(p, num(t, "12345"), num(t, "10"), false)
	if err != nil || q.Plain() != "234" || !q.Overflow {
		t.Fatalf("12345 DIV 10: %s (%v)", q.Plain(), err)
	}
	m, err := rpgops.Mvr(pic(t, 4, 0), rem)
	if err != nil || m.Plain() != "5" {
		t.Fatalf("MVR %s (%v)", m.Plain(), err)
	}
	q, rem, err = rpgops.Div(p, num(t, "-13"), num(t, "4"), false)
	if err != nil || q.Plain() != "-3" {
		t.Fatalf("-13 DIV 4: %s (%v)", q.Plain(), err)
	}
	if m, err = rpgops.Mvr(p, rem); err != nil || m.Plain() != "-1" {
		t.Fatalf("MVR %s (%v)", m.Plain(), err)
	}
}

func TestGolden_ZeroDivisorLeavesTheResultAlone(t *testing.T) {
	var c domain.Calc
	before := c.Dec(domain.PicDamt, "7.00")
	q, _ := c.Div(domain.PicDamt, before, c.Lit("0"), false)
	if !errors.Is(c.Err, rpgops.ErrDivideByZero) {
		t.Fatalf("err %v", c.Err)
	}
	if before.Plain() != "7.00" || q.Plain() != "0.00" {
		t.Fatalf("result changed: %s %s", before.Plain(), q.Plain())
	}
	_, _, err := rpgops.Div(pic(t, 3, 0), num(t, "5"), num(t, "0"), false)
	if !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("rpgops: %v", err)
	}
}

// CALC: EXTENDED = PRICE * QTY - DISCOUNT, gross MULT(H), discount amount DIV(H) 100.
func TestGolden_ExtendedLine(t *testing.T) {
	cases := []struct{ prc, qty, dsc, want string }{
		{"10.00", "1", "0", "10.00"},
		{"10.00", "2", "15", "17.00"},
		{"3.33", "3", "10", "8.99"},          // 0.999 rounds to 1.00 (without (H): 0.99 and 9.00)
		{"0.01", "1", "50", "0.00"},          // 0.005 rounds half away from zero to 0.01
		{"0.03", "1", "50", "0.01"},          // discount 0.015 rounds to 0.02
		{"99999.99", "99", "99", "98999.99"}, // gross 9899999.01, discount 9800999.02
		{"-1.50", "2", "10", "-2.70"},
		{"0.00", "5", "99", "0.00"},
	}
	for _, c := range cases {
		var calc domain.Calc
		got := calc.Extend(calc.Dec(domain.PicPrc, c.prc), calc.Dec(domain.PicQty, c.qty), calc.Dec(domain.PicDsc, c.dsc))
		if calc.Err != nil {
			t.Fatalf("%v", calc.Err)
		}
		if got.Plain() != c.want {
			t.Errorf("%s x %s less %s%%: %s, want %s", c.prc, c.qty, c.dsc, got.Plain(), c.want)
		}
	}
}

// ODDISC = XDSC DIV 100 into 3,2.
func TestGolden_DiscountFraction(t *testing.T) {
	for _, c := range []struct{ dsc, want string }{{"0", "0.00"}, {"15", "0.15"}, {"99", "0.99"}} {
		var calc domain.Calc
		q, _ := calc.Div(domain.PicDisc, calc.Dec(domain.PicDsc, c.dsc), calc.Lit("100"), false)
		if calc.Err != nil || q.Plain() != c.want {
			t.Errorf("%s DIV 100: %s (%v)", c.dsc, q.Plain(), calc.Err)
		}
	}
}

// CVTCYM: MMDDYY to CYYMMDD, YY under 40 is 20YY.
func TestGolden_CvtCymWindow(t *testing.T) {
	for _, c := range []struct{ mdy, want string }{
		{"123199", "991231"}, {"010100", "1000101"}, {"123139", "1391231"}, {"010140", "400101"}, {"022900", "1000229"},
	} {
		var calc domain.Calc
		got := calc.CvtCym(calc.Dec(domain.PicDate, c.mdy))
		if calc.Err != nil || got.Plain() != c.want {
			t.Errorf("%s: %s want %s (%v)", c.mdy, got.Plain(), c.want, calc.Err)
		}
	}
}

// DATCHK as inferred: zero passes, months 1 to 12, days from the DAYS table, 29 February
// in a leap year.
func TestGolden_DateCheck(t *testing.T) {
	for _, c := range []struct {
		mdy     string
		invalid bool
	}{
		{"0", false}, {"10126", false}, {"123199", false}, {"22900", false}, {"22901", true}, {"22804", false},
		{"133126", true}, {"1226", true}, {"43126", true}, {"43026", false}, {"123126", false}, {"100", true},
	} {
		var calc domain.Calc
		got := calc.DateCheck(calc.Dec(domain.PicDate, c.mdy))
		if calc.Err != nil || got != c.invalid {
			t.Errorf("%s: invalid %v want %v (%v)", c.mdy, got, c.invalid, calc.Err)
		}
	}
}

// OHTOTL is the items only; WTOT of NW620R adds the freight, 11,2.
func TestGolden_InvoiceAmounts(t *testing.T) {
	d := func(p cobolnum.Pic, s string) cobolnum.Dec { return parse(t, p, s) }
	one := domain.InvoiceData{
		Header:  domain.OrderHeader{Order: d(domain.PicOrd, "123"), OrderDate: d(domain.PicCymd, "1261225"), Freight: d(domain.PicFrt, "5.50"), Customer: "ACME"},
		Company: "Northwind",
		Lines: []domain.InvoiceLine{
			{Line: d(domain.PicLine, "1"), Product: d(domain.PicPrd, "100"), Quantity: d(domain.PicQty, "3"), Price: d(domain.PicPrice, "3.33"), Discount: d(domain.PicDisc, "0.10"), ProductName: "Widget"},
		},
	}
	inv, err := domain.RenderInvoice(one)
	if err != nil {
		t.Fatal(err)
	}
	// 1 - 0.10 = 0.9000; 3.33 x 0.9000 = 2.997 rounded 3.00 (H); x 3 = 9.00; plus freight 5.50.
	for _, want := range []string{"9.00", "5.50", "14.50"} {
		if !contains(inv.Text, want) {
			t.Errorf("invoice lacks %s:\n%s", want, inv.Text)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
