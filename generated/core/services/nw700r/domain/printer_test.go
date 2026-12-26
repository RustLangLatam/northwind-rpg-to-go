package domain_test

import (
	"errors"
	"strings"
	"testing"

	"milton_prism/core/services/nw700r/domain"
)

func line(s string) *domain.Line {
	l := domain.NewLine()
	if err := l.Put(len(s), len(s), s); err != nil {
		panic(err)
	}
	return l
}

func TestLinePutPlacesFieldByEndPosition(t *testing.T) {
	l := domain.NewLine()
	if err := l.Put(10, 8, "12/25/26"); err != nil {
		t.Fatal(err)
	}
	if err := l.Put(132, 3, "ABCDE"); err != nil { // cut to the field width
		t.Fatal(err)
	}
	s := l.String()
	if len(s) != 132 || s[2:10] != "12/25/26" || s[129:] != "ABC" || strings.TrimSpace(s[:2]) != "" {
		t.Fatalf("line %q", s)
	}
}

func TestLinePutRefusesFieldsOutsideTheLine(t *testing.T) {
	for _, c := range [][2]int{{133, 3}, {2, 3}, {5, 0}} {
		if err := domain.NewLine().Put(c[0], c[1], "x"); !errors.Is(err, domain.ErrFieldPosition) {
			t.Errorf("end %d width %d: %v", c[0], c[1], err)
		}
	}
}

func TestLinePutKeepsOneColumnPerCharacter(t *testing.T) {
	l := domain.NewLine()
	if err := l.Put(6, 5, "Zoë"); err != nil {
		t.Fatal(err)
	}
	if got := []rune(l.String()); string(got[1:4]) != "Zoë" || len(got) != 132 {
		t.Fatalf("line %q", l.String())
	}
}

func TestPrinterSpacingAndSkip(t *testing.T) {
	p := domain.NewPrinter()
	p.Print(domain.Spacing{SpaceAfter: 2, SkipBefore: 1}, line("H"))
	p.Print(domain.Spacing{SpaceAfter: 1}, line("D"))
	p.Print(domain.Spacing{SpaceBefore: 1, SpaceAfter: 2}, line("T"))
	var got []string
	for _, r := range p.Records() {
		got = append(got, strings.TrimSpace(r.Text))
	}
	if strings.Join(got, "|") != "H||D||T" {
		t.Fatalf("records %q", got)
	}
}

func TestPrinterOverflowAtLine59And60And61(t *testing.T) {
	for _, c := range []struct {
		lines int
		of    bool
	}{{59, false}, {60, true}, {61, true}} {
		p := domain.NewPrinter()
		for i := 0; i < c.lines; i++ {
			p.Print(domain.Spacing{SpaceAfter: 1}, line("D"))
		}
		if p.Overflow() != c.of {
			t.Errorf("%d lines: OF %v, want %v", c.lines, p.Overflow(), c.of)
		}
		p.ResetOverflow()
		if p.Overflow() {
			t.Error("OF stays on after reset")
		}
	}
}

func TestPrinterSkipToLineOneStartsANewPage(t *testing.T) {
	p := domain.NewPrinter()
	p.Print(domain.Spacing{SpaceAfter: 1, SkipBefore: 1}, line("A"))
	p.Print(domain.Spacing{SpaceAfter: 1, SkipBefore: 1}, line("B"))
	rs := p.Records()
	if len(rs) != 2 || rs[0].NewPage || !rs[1].NewPage {
		t.Fatalf("records %+v", rs)
	}
}

func TestPrinterLinePastPageLengthWrapsToNextPage(t *testing.T) {
	p := domain.NewPrinter()
	for i := 0; i < domain.PageLength+1; i++ {
		p.Print(domain.Spacing{SpaceAfter: 1}, line("D"))
	}
	rs := p.Records()
	if len(rs) != domain.PageLength+1 || !rs[domain.PageLength].NewPage || rs[domain.PageLength-1].NewPage {
		t.Fatalf("%d records, page flags wrong", len(rs))
	}
}

func TestDomainErrorsAreClassified(t *testing.T) {
	cause := errors.New("x")
	for _, err := range []error{domain.ErrStoreUnavailable(cause), domain.ErrRowCapReached(cause), domain.ErrTextNotInCCSID(cause), domain.ErrReportNotWritten(cause), domain.ErrReportLayout(cause)} {
		if !errors.Is(err, cause) {
			t.Errorf("%v does not wrap its cause", err)
		}
	}
}
