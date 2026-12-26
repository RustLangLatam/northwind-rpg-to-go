package domain_test

import (
	"errors"
	"strings"
	"testing"

	"milton_prism/core/services/nw620r/domain"
	"milton_prism/pkg/rpgops"
)

func text(t *testing.T, s string) func(int) ([]byte, error) {
	return func(int) ([]byte, error) {
		c, err := rpgops.NewChar(domain.LineWidth, s)
		if err != nil {
			t.Fatal(err)
		}
		return c.Bytes(), nil
	}
}

func TestSpoolEmpty(t *testing.T) {
	var s domain.Spool
	if !s.Empty() {
		t.Fatal("a new spool is empty")
	}
	b, err := s.Bytes()
	if err != nil || len(b) != 0 {
		t.Fatalf("%q %v", b, err)
	}
}

func TestSpoolSpacingAndPages(t *testing.T) {
	var s domain.Spool
	var pages []int
	rec := func(sp domain.Spacing, label string) {
		err := s.Print(sp, func(p int) ([]byte, error) { pages = append(pages, p); return text(t, label)(p) })
		if err != nil {
			t.Fatal(err)
		}
	}
	rec(domain.Spacing{SkipBefore: 1, SpaceAfter: 2}, "A")  // line 1, head 3
	rec(domain.Spacing{SpaceBefore: 1, SpaceAfter: 1}, "B") // line 4, head 5
	rec(domain.Spacing{SkipBefore: 1}, "C")                 // new page, line 1
	if len(pages) != 3 || pages[0] != 1 || pages[1] != 1 || pages[2] != 2 {
		t.Fatalf("pages %v", pages)
	}
	b, err := s.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	parts := strings.Split(doc, "\f")
	if len(parts) != 2 {
		t.Fatalf("pages in document %d", len(parts))
	}
	p1 := strings.Split(strings.TrimSuffix(parts[0], "\n"), "\n")
	if len(p1) != 4 || strings.TrimSpace(p1[0]) != "A" || strings.TrimSpace(p1[1]) != "" || strings.TrimSpace(p1[3]) != "B" {
		t.Fatalf("page 1 %q", p1)
	}
	if strings.TrimSpace(parts[1]) != "C" {
		t.Fatalf("page 2 %q", parts[1])
	}
}

func TestSpoolOverflowIndicator(t *testing.T) {
	for _, tc := range []struct {
		line int
		want bool
	}{{domain.OverflowLine - 1, false}, {domain.OverflowLine, true}, {domain.OverflowLine + 1, true}} {
		var s domain.Spool
		if err := s.Print(domain.Spacing{SkipBefore: tc.line}, text(t, "X")); err != nil {
			t.Fatal(err)
		}
		if s.Overflow() != tc.want {
			t.Fatalf("line %d: overflow %v", tc.line, s.Overflow())
		}
		s.SetOverflowOff()
		if s.Overflow() {
			t.Fatal("SETOFF OF")
		}
	}
}

func TestSpoolRejectsWrongWidthAndBuildErrors(t *testing.T) {
	var s domain.Spool
	err := s.Print(domain.Spacing{}, func(int) ([]byte, error) { return []byte("short"), nil })
	if !errors.Is(err, domain.ErrLineWidth) {
		t.Fatalf("got %v", err)
	}
	boom := errors.New("boom")
	if err := s.Print(domain.Spacing{}, func(int) ([]byte, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	if !s.Empty() {
		t.Fatal("a refused record prints nothing")
	}
}
