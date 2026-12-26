package domain_test

import (
	"strconv"
	"strings"
	"testing"

	"milton_prism/core/services/nw600r/domain"
)

func invoice(t *testing.T, n int, qty, price, disc string) domain.Invoice {
	t.Helper()
	var c domain.Calc
	d := domain.InvoiceData{
		Header: domain.OrderHeader{
			Order: c.Dec(domain.PicOrd, "123"), OrderDate: c.Dec(domain.PicCymd, "1260105"), Freight: c.Dec(domain.PicFrt, "0"),
			Customer: "ACME", ShipName: "Acme Corp",
		},
		Company: "Northwind", CustomerName: "Acme Corp",
	}
	for i := 1; i <= n; i++ {
		d.Lines = append(d.Lines, domain.InvoiceLine{
			Line: c.Dec(domain.PicLine, strconv.Itoa(i)), Product: c.Dec(domain.PicPrd, "100"), Quantity: c.Dec(domain.PicQty, qty),
			Price: c.Dec(domain.PicPrice, price), Discount: c.Dec(domain.PicDisc, disc), ProductName: "Widget",
		})
	}
	if c.Err != nil {
		t.Fatal(c.Err)
	}
	inv, err := domain.RenderInvoice(d)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// The overflow line is 60 and the first detail is on line 11: the 50th detail is printed on
// line 60 and turns the indicator on, so the heading repeats only before a 51st.
func TestInvoice_OverflowAtNMinusOneNAndNPlusOne(t *testing.T) {
	for _, c := range []struct{ lines, pages int }{{0, 1}, {1, 1}, {49, 1}, {50, 1}, {51, 2}, {99, 2}, {100, 2}, {101, 3}} {
		inv := invoice(t, c.lines, "1", "1.00", "0")
		if got := strings.Count(inv.Text, "\f") + 1; got != c.pages {
			t.Errorf("%d lines: %d pages, want %d", c.lines, got, c.pages)
		}
		// Every heading is 6 records, every detail 1, the totals 3.
		if want := 6*c.pages + c.lines + 3; inv.Records != want {
			t.Errorf("%d lines: %d records, want %d", c.lines, inv.Records, want)
		}
	}
}

func TestInvoice_HeadingRepeatsWithItsPageNumber(t *testing.T) {
	inv := invoice(t, 51, "1", "1.00", "0")
	pages := strings.Split(inv.Text, "\f")
	if len(pages) != 2 || !strings.Contains(pages[0], "PAGE   1") || !strings.Contains(pages[1], "PAGE   2") {
		t.Fatalf("pages %d", len(pages))
	}
	// The second page starts with the first heading line at line 1; its details follow the
	// column headings, and only the last page carries the totals.
	if !strings.HasPrefix(pages[1], "Northwind") || strings.Contains(pages[0], "TOTAL DUE") || !strings.Contains(pages[1], "TOTAL DUE") {
		t.Fatal("page layout")
	}
}

func TestInvoice_RecordsAre132CharactersWithTheirBlanks(t *testing.T) {
	inv := invoice(t, 2, "1", "1.00", "0")
	for _, page := range strings.Split(inv.Text, "\f") {
		for _, l := range strings.Split(strings.TrimSuffix(page, "\n"), "\n") {
			if len(l) != 132 {
				t.Fatalf("line of %d characters: %q", len(l), l)
			}
		}
	}
	first := strings.SplitN(inv.Text, "\n", 2)[0]
	if first[:9] != "Northwind" || first[57:70] != "I N V O I C E" {
		t.Fatalf("heading %q", first[:90])
	}
}

func TestInvoice_EditCodesAtZeroAndTheFieldLimits(t *testing.T) {
	zero := invoice(t, 1, "0", "0", "0")
	// Code 1 prints zero as .00 on a field with decimals and as 0 on one without.
	if !strings.Contains(zero.Text, "     0") || !strings.Contains(zero.Text, " .00") {
		t.Fatalf("zero values:\n%s", zero.Text)
	}
	limit := invoice(t, 1, "99999", "9999999.99", "0.99")
	// 1 - 0.99 = 0.0100; 9999999.99 x 0.0100 = 100000.00 (H); x 99999 = 9,999,900,000.00 does not
	// fit WEXT 11,2: its high-order digit is lost as RPG stores it.
	for _, want := range []string{"99,999", "9,999,999.99", " .99"} {
		if !strings.Contains(limit.Text, want) {
			t.Errorf("missing %q:\n%s", want, limit.Text)
		}
	}
}
