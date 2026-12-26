package application_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"milton_prism/core/services/nw700r/domain"
	"milton_prism/core/shared/domainerr"
)

func heading1(date string, page string) string {
	return at(10, date, 40, "NORTHWIND TRADERS", 70, "CUSTOMER LIST BY COUNTRY", 76, "PAGE", 80, page)
}

func heading2() string {
	return at(6, "CUST", 20, "COMPANY", 55, "CITY", 75, "COUNTRY", 78, "ST")
}

func detail(c domain.Customer) string {
	return at(6, fmt.Sprintf("%-5s", c.Number), 48, fmt.Sprintf("%-40s", c.Name), 64, fmt.Sprintf("%-15s", c.City), 80, fmt.Sprintf("%-15s", c.Country), 82, c.Status)
}

func TestRunPrintsHeadingsDetailsAndTotals(t *testing.T) {
	a := cust("ALFKI", "Alfreds Futterkiste", "Berlin", "Germany")
	b := cust("BLAUS", "Blauer See Delikatessen", "Mannheim", "Germany")
	c := cust("CACTU", "Cactus Comidas", "Buenos Aires", "Argentina")
	w := &memWriter{}
	sum, err := newService(&memRepo{rows: []domain.Customer{a, b, c}}, w, clockAt(2026, time.December, 25)).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if sum.Customers != 3 || sum.Lines != 15 || w.calls != 1 {
		t.Fatalf("summary %+v, writes %d", sum, w.calls)
	}
	want := []string{
		heading1("12/25/26", "   1"), blank(), heading2(), blank(),
		detail(a), detail(b),
		blank(), at(30, "CUSTOMERS IN COUNTRY", 40, "    2"),
		blank(), detail(c),
		blank(), at(30, "CUSTOMERS IN COUNTRY", 40, "    1"),
		blank(), blank(), at(30, "TOTAL CUSTOMERS", 40, "    3"),
	}
	got := texts(w.records)
	if len(got) != len(want) {
		t.Fatalf("%d lines, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d:\n got %q\nwant %q", i+1, got[i], want[i])
		}
		if len(got[i]) != domain.LineWidth {
			t.Errorf("line %d is %d characters", i+1, len(got[i]))
		}
	}
}

// The first record sets L1 but skips total time: no total line precedes the first group.
func TestRunNoTotalBeforeFirstGroup(t *testing.T) {
	w := &memWriter{}
	_, err := newService(&memRepo{rows: []domain.Customer{cust("ALFKI", "A", "B", "Germany")}}, w, clockAt(2026, time.January, 5)).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := texts(w.records)
	if strings.Contains(strings.Join(got[:5], ""), "CUSTOMERS IN COUNTRY") {
		t.Fatal("a total line precedes the first group")
	}
	if got[0] != heading1(" 1/05/26", "   1") {
		t.Fatalf("heading %q", got[0])
	}
}

// A primary file with no record still prints the headings and the L1 and LR totals,
// with the zero-suppressed counts blank.
func TestRunNoRecordStillPrintsTotals(t *testing.T) {
	w := &memWriter{}
	sum, err := newService(&memRepo{}, w, clockAt(2026, time.December, 25)).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		heading1("12/25/26", "   1"), blank(), heading2(), blank(),
		blank(), at(30, "CUSTOMERS IN COUNTRY"),
		blank(), blank(), at(30, "TOTAL CUSTOMERS"),
	}
	got := texts(w.records)
	if sum.Customers != 0 || len(got) != len(want) {
		t.Fatalf("summary %+v, %d lines", sum, len(got))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: got %q want %q", i+1, got[i], want[i])
		}
	}
}

// Level breaks compare the country as the host does: equal under blank padding, and
// 'abc' differs from 'ABC'.
func TestRunControlBreakComparesFixedLengthFields(t *testing.T) {
	w := &memWriter{}
	rows := []domain.Customer{
		cust("00001", "A", "X", "Peru"), cust("00002", "B", "X", "Peru   "), // same country, padded
		cust("00003", "C", "X", "abc"), cust("00004", "D", "X", "ABC"),
	}
	if _, err := newService(&memRepo{rows: rows}, w, clockAt(2026, time.March, 1)).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	var counts []string
	for _, line := range texts(w.records) {
		if strings.HasPrefix(strings.TrimSpace(line), "CUSTOMERS IN COUNTRY") {
			counts = append(counts, strings.TrimSpace(line[30:40]))
		}
	}
	if fmt.Sprint(counts) != "[2 1 1]" {
		t.Fatalf("group counts %v, want [2 1 1]", counts)
	}
}

// The count of a country starts again at zero after its total (B, blank after), while
// TOTAL keeps counting.
func TestRunCountersResetPerCountry(t *testing.T) {
	var rows []domain.Customer
	for i := 0; i < 3; i++ {
		rows = append(rows, cust(fmt.Sprintf("A%04d", i), "N", "C", "Chile"))
	}
	rows = append(rows, cust("B0001", "N", "C", "Peru"))
	w := &memWriter{}
	if _, err := newService(&memRepo{rows: rows}, w, clockAt(2026, time.March, 1)).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(texts(w.records), "\n")
	for _, s := range []string{"    3", "    1", "    4"} {
		if !strings.Contains(joined, s) {
			t.Errorf("missing count %q", s)
		}
	}
}

// Heading dates across the century boundary: UDATE has a two-digit year.
func TestRunHeadingDateAcrossCentury(t *testing.T) {
	for _, c := range []struct {
		y    int
		m    time.Month
		d    int
		want string
	}{{1999, time.December, 31, "12/31/99"}, {2000, time.January, 1, " 1/01/00"}, {2026, time.October, 10, "10/10/26"}} {
		w := &memWriter{}
		if _, err := newService(&memRepo{}, w, clockAt(c.y, c.m, c.d)).Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if w.records[0].Text != heading1(c.want, "   1") {
			t.Errorf("%v: %q", c.want, w.records[0].Text)
		}
	}
}

// The overflow line is 60 and the first detail prints on line 5: 55 details end on
// line 59, 56 end on line 60 (OF on, but no line follows), and the 57th detail finds OF
// on, so the headings print again on a new page before it.
func TestRunOverflowAtNMinusOneNAndNPlusOne(t *testing.T) {
	for _, c := range []struct{ n, pages int }{{55, 1}, {56, 1}, {57, 2}} {
		var rows []domain.Customer
		for i := 0; i < c.n; i++ {
			rows = append(rows, cust(fmt.Sprintf("%05d", i), "N", "C", "Chile"))
		}
		w := &memWriter{}
		if _, err := newService(&memRepo{rows: rows}, w, clockAt(2026, time.March, 1)).Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		var starts []int
		for i, r := range w.records {
			if r.NewPage {
				starts = append(starts, i)
			}
		}
		if len(starts) != c.pages-1 {
			t.Fatalf("%d customers: %d new pages, want %d", c.n, len(starts), c.pages-1)
		}
		if c.pages == 2 {
			at := starts[0]
			if w.records[at].Text != heading1("03/01/26", "   2") && w.records[at].Text != heading1(" 3/01/26", "   2") {
				t.Fatalf("second page starts with %q", w.records[at].Text)
			}
			if w.records[at+2].Text != heading2() || w.records[at+4].Text != detail(cust("00056", "N", "C", "Chile")) {
				t.Fatal("second page headings or first detail wrong")
			}
		}
	}
}

func TestRunStoreErrorIsReturnedAndNothingIsWritten(t *testing.T) {
	boom := domainerr.New(domainerr.Unavailable, "down")
	w := &memWriter{}
	_, err := newService(&memRepo{err: boom}, w, clockAt(2026, time.March, 1)).Run(context.Background())
	if !errors.Is(err, boom) || w.calls != 0 {
		t.Fatalf("err %v, writes %d", err, w.calls)
	}
}

func TestRunWriterErrorIsReturned(t *testing.T) {
	boom := domain.ErrReportNotWritten(errors.New("disk full"))
	_, err := newService(&memRepo{}, &memWriter{err: boom}, clockAt(2026, time.March, 1)).Run(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
}

func TestRunCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := &memWriter{}
	_, err := newService(&memRepo{rows: []domain.Customer{cust("1", "A", "B", "C")}}, w, clockAt(2026, time.March, 1)).Run(ctx)
	if !errors.Is(err, context.Canceled) || w.calls != 0 {
		t.Fatalf("err %v, writes %d", err, w.calls)
	}
}

// A country holding a character CCSID 37 cannot encode is refused, never ordered by guess.
func TestRunUnrepresentableCountryIsInvalidArgument(t *testing.T) {
	rows := []domain.Customer{cust("1", "A", "B", "Peru"), cust("2", "A", "B", "Per\u20ac")}
	w := &memWriter{}
	_, err := newService(&memRepo{rows: rows}, w, clockAt(2026, time.March, 1)).Run(context.Background())
	if k, _ := domainerr.KindOf(err); k != domainerr.InvalidArgument || w.calls != 0 {
		t.Fatalf("err %v (kind %v), writes %d", err, k, w.calls)
	}
}
