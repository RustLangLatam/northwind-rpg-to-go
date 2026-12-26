package domain_test

import (
	"strings"
	"testing"

	"milton_prism/core/services/nw300r/domain"
)

func TestEdtChk_Rules(t *testing.T) {
	t.Parallel()
	ok := domain.Supplier{Name: "Acme", Cnty: "Chile", Phon: "(555) 123-4567"}
	for _, tc := range []struct {
		name string
		s    domain.Supplier
		want domain.Edit
	}{
		{"clean", ok, domain.Edit{}},
		{"blank name", domain.Supplier{Name: "   ", Cnty: "Chile"}, domain.Edit{Ind50: true, Ind51: true}},
		{"blank country", domain.Supplier{Name: "Acme"}, domain.Edit{Ind50: true, Ind53: true}},
		{"letters in phone", domain.Supplier{Name: "Acme", Cnty: "C", Phon: "555-CALL"}, domain.Edit{Ind50: true, Ind54: true}},
		{"plus in phone", domain.Supplier{Name: "Acme", Cnty: "C", Phon: "+49 30"}, domain.Edit{Ind50: true, Ind54: true}},
		{"all digits and punctuation", domain.Supplier{Name: "Acme", Cnty: "C", Phon: "0123456789()-. "}, domain.Edit{}},
		{"fax is not checked any more", domain.Supplier{Name: "Acme", Cnty: "C", Fax: "ABC"}, domain.Edit{}},
		{"everything wrong", domain.Supplier{Phon: "x"}, domain.Edit{Ind50: true, Ind51: true, Ind53: true, Ind54: true}},
	} {
		if got := domain.EdtChk(tc.s); got != tc.want {
			t.Errorf("%s: got %+v want %+v", tc.name, got, tc.want)
		}
	}
}

func TestMovelMsg_ReplacesTheLeftFiftyBytes(t *testing.T) {
	t.Parallel()
	got, err := domain.MovelMsg("", domain.MsgChanged)
	if err != nil || got != "Supplier changed" {
		t.Fatalf("%q %v", got, err)
	}
	// the later message wins even when it is shorter: the entry is padded to 50
	if got, _ = domain.MovelMsg("Customer has products - not deleted", domain.MsgAdded); got != "Supplier added" {
		t.Fatalf("%q", got)
	}
	// bytes 51 to 78 of MSGLIN are not touched by MOVEL
	long := strings.Repeat("x", 78)
	got, _ = domain.MovelMsg(long, domain.MsgDeleted)
	if got != "Supplier deleted"+strings.Repeat(" ", 34)+strings.Repeat("x", 28) {
		t.Fatalf("%q", got)
	}
	if got, _ = domain.MovelMsg("", domain.MsgNoRows); got != "No suppliers found" {
		t.Fatalf("%q", got)
	}
	if got, _ = domain.MovelMsg("", domain.MsgNotFound); got != "Customer not found" {
		t.Fatalf("%q", got)
	}
	if _, err := domain.MovelMsg("é", domain.MsgNotFound); err == nil {
		t.Fatal("a character outside the single-byte range must be refused")
	}
}

func TestKeyComparison_UnderBlankPadding(t *testing.T) {
	t.Parallel()
	if !domain.SameKey("ABC", "ABC   ") || domain.SameKey("ABC", "ABD") || !domain.SameKey("", "   ") {
		t.Fatal("SameKey")
	}
	if !domain.IsBlank("") || !domain.IsBlank("  ") || domain.IsBlank(" a") {
		t.Fatal("IsBlank")
	}
}

func TestSupplierNumbers_Conversions(t *testing.T) {
	t.Parallel()
	d, err := domain.SupFromInt(42)
	if err != nil || d.Plain() != "42" {
		t.Fatalf("%v %v", d, err)
	}
	n, err := domain.SupInt(d)
	if err != nil || n != 42 {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := domain.SupFromText("12x"); err == nil {
		t.Fatal("not a number")
	}
	last, _ := domain.SupFromInt(41)
	next, err := domain.NextSupplier(last, true)
	if err != nil || next.Plain() != "42" {
		t.Fatalf("%v %v", next, err)
	}
	first, err := domain.NextSupplier(last, false)
	if err != nil || first.Plain() != "1" {
		t.Fatalf("%v %v", first, err)
	}
	top, _ := domain.SupFromInt(99999)
	wrapped, err := domain.NextSupplier(top, true)
	if err != nil || wrapped.Plain() != "0" {
		t.Fatalf("%v %v", wrapped, err)
	}
}
