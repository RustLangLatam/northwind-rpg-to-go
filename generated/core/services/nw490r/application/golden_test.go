package application_test

import (
	"context"
	"errors"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw490r/application"
	"milton_prism/core/services/nw490r/domain"
	"milton_prism/pkg/rpgops"
)

type repoStub struct {
	rows []domain.ProductRow
	err  error
	pos  string
}

func (r *repoStub) ReadFrom(_ context.Context, pos string, limit int) ([]domain.ProductRow, error) {
	r.pos = pos
	if r.err != nil {
		return nil, r.err
	}
	if len(r.rows) > limit {
		return r.rows[:limit], nil
	}
	return r.rows, nil
}

func dec(t *testing.T, pic cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := pic.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func eq(t *testing.T, got cobolnum.Dec, want string) {
	t.Helper()
	w := dec(t, got.Pic(), want)
	if got.Cmp(w) != 0 {
		t.Fatalf("got %s want %s", got.Plain(), want)
	}
}

func TestPkeyLimitsAndNegative(t *testing.T) {
	for _, s := range []string{"99999", "-99999", "0", "-1"} {
		d := dec(t, domain.PkeyPic(), s)
		res, err := rpgops.ZAdd(domain.PkeyPic(), d.Num(), false)
		if err != nil || res.Overflow {
			t.Fatalf("%s: %v", s, err)
		}
		eq(t, res.Dec, s)
	}
}

func TestHighOrderTruncationOnStore(t *testing.T) {
	p3, _ := rpgops.NewPic(3, 0)
	a := dec(t, p3, "999")
	one := dec(t, p3, "1")
	res, err := rpgops.Add(p3, a.Num(), one.Num(), false)
	if err != nil || !res.Overflow {
		t.Fatalf("overflow expected: %v", err)
	}
	eq(t, res.Dec, "0")
	// PKEY 5,0: 99999 + 1 stores 00000.
	p5 := domain.PkeyPic()
	big := dec(t, p5, "99999")
	res, err = rpgops.Add(p5, big.Num(), dec(t, p5, "1").Num(), false)
	if err != nil || !res.Overflow {
		t.Fatalf("overflow expected: %v", err)
	}
	eq(t, res.Dec, "0")
}

func TestDecimalsDroppedAndHalfAdjusted(t *testing.T) {
	p2, _ := rpgops.NewPic(7, 2)
	src, _ := rpgops.NewPic(7, 3)
	x := dec(t, src, "12.349")
	res, err := rpgops.ZAdd(p2, x.Num(), false)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, res.Dec, "12.34")
	n := dec(t, src, "-0.005")
	res, err = rpgops.ZAdd(p2, n.Num(), true)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, res.Dec, "-0.01")
	// A whole-number PKEY drops every decimal.
	res, err = rpgops.ZAdd(domain.PkeyPic(), x.Num(), false)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, res.Dec, "12")
}

func TestDivMvrAndZeroDivisor(t *testing.T) {
	p3, _ := rpgops.NewPic(3, 0)
	p5, _ := rpgops.NewPic(5, 0)
	a, b := dec(t, p5, "12345"), dec(t, p3, "10")
	q, rem, err := rpgops.Div(p3, a.Num(), b.Num(), false)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, q.Dec, "234")
	r, err := rpgops.Mvr(p3, rem)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, r.Dec, "5")
	n, f := dec(t, p3, "-13"), dec(t, p3, "4")
	q, rem, err = rpgops.Div(p3, n.Num(), f.Num(), false)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, q.Dec, "-3")
	r, err = rpgops.Mvr(p3, rem)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, r.Dec, "-1")
	if _, _, err = rpgops.Div(p3, n.Num(), dec(t, p3, "0").Num(), false); !errors.Is(err, rpgops.ErrDivideByZero) {
		t.Fatalf("zero divisor: %v", err)
	}
}

func TestParsePkeyRange(t *testing.T) {
	for _, v := range []int32{-99999, -1, 0, 99999} {
		if _, err := domain.ParsePkey(v); err != nil {
			t.Fatalf("%d: %v", v, err)
		}
	}
	for _, v := range []int32{100000, -100000} {
		if _, err := domain.ParsePkey(v); err == nil {
			t.Fatalf("%d accepted", v)
		}
	}
}

func rows(t *testing.T, n int) []domain.ProductRow {
	var out []domain.ProductRow
	for i := 1; i <= n; i++ {
		d := dec(t, domain.PkeyPic(), "7")
		out = append(out, domain.ProductRow{Number: d, Name: "N"})
	}
	return out
}

func TestLoadIndicatorsAndCap(t *testing.T) {
	svc := application.NewService(&repoStub{})
	l, err := svc.Load(context.Background(), "")
	if err != nil || l.SubfileDisplay || !l.SubfileDisplayCtl || l.SubfileClear || !l.SubfileEnd || len(l.Rows) != 0 {
		t.Fatalf("empty: %+v %v", l, err)
	}
	svc = application.NewService(&repoStub{rows: rows(t, 301)})
	l, err = svc.Load(context.Background(), "AB")
	if err != nil || !l.SubfileDisplay || len(l.Rows) != 300 {
		t.Fatalf("full: %d %v", len(l.Rows), err)
	}
	if len(l.Rows[0].Name) != domain.NameLen {
		t.Fatalf("W1NAME is 36 characters: %q", l.Rows[0].Name)
	}
}

func TestLoadErrors(t *testing.T) {
	boom := errors.New("boom")
	if _, err := application.NewService(&repoStub{err: boom}).Load(context.Background(), ""); !errors.Is(err, boom) {
		t.Fatalf("repo error: %v", err)
	}
	if _, err := application.NewService(&repoStub{}).Load(context.Background(), "123456789012345678901"); err == nil {
		t.Fatal("W1POS over 20 accepted")
	}
}

func TestFitNameMovel(t *testing.T) {
	got := domain.FitName("0123456789012345678901234567890123456789")
	if got != "012345678901234567890123456789012345" {
		t.Fatalf("got %q", got)
	}
}

func TestChoose(t *testing.T) {
	svc := application.NewService(&repoStub{})
	pkey := dec(t, domain.PkeyPic(), "5")
	out, ok, err := svc.Choose(pkey, []domain.Option{{Opt: " ", Key: "9"}})
	if err != nil || ok {
		t.Fatalf("blank option selects nothing: %v", err)
	}
	eq(t, out, "5")
	out, ok, err = svc.Choose(pkey, []domain.Option{{Opt: " ", Key: "9"}, {Opt: "1", Key: "00042"}, {Opt: "1", Key: "7"}})
	if err != nil || !ok {
		t.Fatal(err)
	}
	eq(t, out, "42")
	if _, _, err = svc.Choose(pkey, []domain.Option{{Opt: "1", Key: "abc"}}); err == nil {
		t.Fatal("bad key accepted")
	}
	if !domain.SamePos("AB ", "AB") || domain.SamePos("AB", "AC") {
		t.Fatal("SamePos")
	}
}
