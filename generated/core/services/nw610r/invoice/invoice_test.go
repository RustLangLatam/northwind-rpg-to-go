package invoice_test

import (
	"strconv"
	"strings"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/core/services/nw610r/invoice"
)

func dec(t *testing.T, pic cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := pic.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func header(t *testing.T, odat string) domain.OrderHeader {
	return domain.OrderHeader{
		Order: dec(t, domain.PicOrd, "1001"), Customer: "C0001", Ordered: dec(t, domain.PicDate7, odat),
		Freight: dec(t, domain.PicFreight, "12.50"), ShipName: "Ship To Name", ShipAddr: "1 Main Street",
		ShipCity: "Berlin", ShipPost: "12209", ShipCnty: "Germany", Total: dec(t, domain.PicMoney, "0"),
	}
}

func line(t *testing.T, n int, qty, price, disc string) invoice.Line {
	return invoice.Line{OrderLine: domain.OrderLine{
		Line: dec(t, domain.PicLine, strconv.Itoa(n)), Product: dec(t, domain.PicProduct, "10"),
		Quantity: dec(t, domain.PicQty, qty), Price: dec(t, domain.PicPrice, price), Discount: dec(t, domain.PicDisc, disc),
	}, ProductName: "Chai"}
}

func render(t *testing.T, odat string, lines ...invoice.Line) (invoice.Document, []string) {
	t.Helper()
	doc, err := invoice.Render(invoice.Input{Company: "ACME TRADING", Header: header(t, odat), CustomerName: "Alfreds", Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	return doc, strings.Split(strings.TrimSuffix(string(doc.Text), "\n"), "\n")
}

func TestEveryRecordIsExactly132CharactersWithTheOSpecPositions(t *testing.T) {
	doc, lines := render(t, "1250731", line(t, 1, "3", "10.00", "0.10"))
	for i, l := range lines {
		if n := len([]rune(strings.TrimPrefix(l, "\f"))); n != invoice.Width {
			t.Fatalf("line %d has %d characters", i+1, n)
		}
	}
	if doc.Records != 10 || doc.Pages != 1 || len(lines) != 15 {
		t.Fatalf("records %d pages %d lines %d", doc.Records, doc.Pages, len(lines))
	}
	// physical lines: headings 1,3,5,6,7,9; detail 11; totals 13-15 (space before 1 after the detail)
	at := func(n int, from, to int) string { return lines[n-1][from-1 : to] }
	l1 := strings.TrimPrefix(lines[0], "\f")
	if !strings.HasPrefix(l1, "ACME TRADING") || l1[57:70] != "I N V O I C E" || l1[72:76] != "PAGE" || l1[76:80] != "   1" {
		t.Fatalf("line 1: %q", l1)
	}
	if at(3, 3, 10) != "ORDER NO" || at(3, 13, 19) != "   1001" || at(3, 27, 30) != "DATE" || at(3, 33, 40) != " 7/31/25" ||
		at(3, 48, 55) != "CUSTOMER" || at(3, 57, 61) != "C0001" {
		t.Fatalf("line 3: %q", lines[2])
	}
	if at(5, 4, 10) != "SOLD TO" || at(5, 13, 19) != "Alfreds" || at(5, 57, 63) != "SHIP TO" || at(5, 65, 76) != "Ship To Name" {
		t.Fatalf("line 5: %q", lines[4])
	}
	if at(6, 45, 57) != "1 Main Street" {
		t.Fatalf("line 6: %q", lines[5])
	}
	if at(7, 65, 70) != "Berlin" || at(7, 81, 85) != "12209" || at(7, 92, 98) != "Germany" {
		t.Fatalf("line 7: %q", lines[6])
	}
	if at(9, 3, 4) != "LN" || at(9, 8, 11) != "ITEM" || at(9, 16, 26) != "DESCRIPTION" || at(9, 59, 61) != "QTY" ||
		at(9, 70, 74) != "PRICE" || at(9, 77, 80) != "DISC" || at(9, 91, 96) != "AMOUNT" {
		t.Fatalf("line 9: %q", lines[8])
	}
	// detail: line 1, item 10, QTY 3, price 10.00, disc .10 (code 3), amount 27.00
	d := lines[10]
	if d[1:4] != "  1" || d[6:11] != "   10" || d[13:17] != "Chai" || !strings.HasSuffix(strings.TrimRight(d[:61], " "), "3") ||
		strings.TrimSpace(d[62:74]) != "10.00" || strings.TrimSpace(d[75:80]) != ".10" || strings.TrimSpace(d[82:96]) != "27.00" {
		t.Fatalf("detail: %q", d)
	}
	// totals: MERCHANDISE 27.00, FREIGHT 12.50, TOTAL DUE 39.50, one blank line before them
	if strings.TrimSpace(lines[11]) != "" || !strings.Contains(lines[12], "MERCHANDISE") || !strings.Contains(lines[13], "FREIGHT") {
		t.Fatalf("totals layout: %q %q", lines[12], lines[13])
	}
	if doc.Subtot.Plain() != "27.00" || doc.Total.Plain() != "39.50" {
		t.Fatalf("subtotal %s total %s", doc.Subtot.Plain(), doc.Total.Plain())
	}
}

func TestOrderDateCenturyBoundary(t *testing.T) {
	cases := map[string]string{
		"0991231": "12/31/99", // 1999
		"1000101": " 1/01/00", // 2000-01-01: CYY 100 -> YY 00
		"1991231": "12/31/99", // 2099
		"0000101": " 1/01/00", // 1900
		"1250731": " 7/31/25",
	}
	for odat, want := range cases {
		_, lines := render(t, odat)
		if got := lines[2][32:40]; got != want {
			t.Errorf("OHODAT %s: %q, want %q", odat, got, want)
		}
	}
}

func TestNetPriceIsRoundedHalfAwayThenTimesQuantity(t *testing.T) {
	// 0.35 * 0.9 = 0.315 -> 0.32 with (H); times 10 = 3.20 (not 3.15 as one multiplication would give)
	doc, _ := render(t, "1250731", line(t, 1, "10", "0.35", "0.10"))
	if doc.Subtot.Plain() != "3.20" || doc.Total.Plain() != "15.70" {
		t.Fatalf("subtotal %s total %s", doc.Subtot.Plain(), doc.Total.Plain())
	}
	// a discount over 100% makes WPCT negative and the net price negative (code 1 shows no sign)
	doc, lines := render(t, "1250731", line(t, 1, "1", "5.00", "1.50"))
	if doc.Subtot.Plain() != "-2.50" || strings.TrimSpace(lines[10][82:96]) != "2.50" {
		t.Fatalf("negative: %s %q", doc.Subtot.Plain(), lines[10])
	}
}

func TestEditCodesAtZeroNegativeAndTheFieldLimit(t *testing.T) {
	_, lines := render(t, "1250731", line(t, 1, "0", "0.00", "0.00"))
	d := lines[10]
	if strings.TrimSpace(d[56:61]) != "0" || strings.TrimSpace(d[62:74]) != ".00" || strings.TrimSpace(d[75:80]) != ".00" || strings.TrimSpace(d[82:96]) != ".00" {
		t.Fatalf("zero: %q", d)
	}
	doc, lines := render(t, "1250731", line(t, 999, "99999", "9999999.99", "0.00"))
	d = lines[10]
	if d[1:4] != "999" || strings.TrimSpace(d[55:61]) != "99,999" || strings.TrimSpace(d[62:74]) != "9,999,999.99" {
		t.Fatalf("limit: %q", d)
	}
	// WEXT is 11,2: the product 999989999000.01 loses its high-order digits as on the host
	if doc.Subtot.Plain() != "989999000.01" || strings.TrimSpace(d[82:96]) != "989,999,000.01" {
		t.Fatalf("overflow: %s %q", doc.Subtot.Plain(), d)
	}
}

func TestOverflowLineAtNMinusOneNAndNPlusOne(t *testing.T) {
	// headings take lines 1-9, detail k prints on line 10+k: detail 50 is on the overflow line 60.
	for _, c := range []struct{ n, pages, records, merch int }{{49, 1, 6 + 49 + 3, 12 + 49}, {50, 1, 6 + 50 + 3, 12 + 50}, {51, 2, 6 + 51 + 6 + 3, 13}} {
		var ls []invoice.Line
		for i := 1; i <= c.n; i++ {
			ls = append(ls, line(t, i, "1", "1.00", "0.00"))
		}
		doc, lines := render(t, "1250731", ls...)
		if doc.Pages != c.pages || doc.Records != c.records {
			t.Fatalf("n=%d: pages %d records %d", c.n, doc.Pages, doc.Records)
		}
		// locate MERCHANDISE's line number on its page
		page, pos := 0, 0
		for _, l := range lines {
			if strings.HasPrefix(l, "\f") {
				page, pos = page+1, 0
			} else if page == 0 {
				page = 1
			}
			pos++
			if strings.Contains(l, "MERCHANDISE") {
				if page != c.pages || pos != c.merch {
					t.Fatalf("n=%d: MERCHANDISE on page %d line %d, want page %d line %d", c.n, page, pos, c.pages, c.merch)
				}
			}
		}
		if c.pages == 2 && !strings.Contains(string(doc.Text), "PAGE   2") {
			t.Fatalf("n=%d: second heading must carry PAGE 2", c.n)
		}
	}
}

func TestNoLinesStillPrintsHeadingAndTotals(t *testing.T) {
	doc, _ := render(t, "1250731")
	if doc.Records != 9 || doc.Subtot.Plain() != "0.00" || doc.Total.Plain() != "12.50" {
		t.Fatalf("records %d subtotal %s total %s", doc.Records, doc.Subtot.Plain(), doc.Total.Plain())
	}
}

func TestNonAsciiTextKeepsRecordsAtTheirWidth(t *testing.T) {
	h := header(t, "1250731")
	h.ShipName = "Müller Großhandel"
	doc, err := invoice.Render(invoice.Input{Company: "Café Ünïcode", Header: h, CustomerName: "Ångström"})
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range strings.Split(strings.TrimSuffix(string(doc.Text), "\n"), "\n") {
		if n := len([]rune(strings.TrimPrefix(l, "\f"))); n != invoice.Width {
			t.Fatalf("line %d: %d characters", i+1, n)
		}
	}
}
