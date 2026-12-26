package application

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw620r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/rpgops"
)

type fakes struct {
	company     string
	companyErr  error
	header      *domain.OrderHeader
	headerErr   error
	lines       []domain.OrderLine
	linesErr    error
	customers   map[string]string
	customerErr error
	products    map[string]string
	productErr  error
	outputErr   error

	productCalls int
	written      []byte
	writes       int
	events       []string
}

func (f *fakes) CompanyName(context.Context) (rpgops.Char, error) {
	f.events = append(f.events, "company")
	if f.companyErr != nil {
		return rpgops.Char{}, f.companyErr
	}
	return rpgops.NewChar(40, f.company)
}

func (f *fakes) Header(context.Context, cobolnum.Dec) (domain.OrderHeader, bool, error) {
	f.events = append(f.events, "header")
	if f.headerErr != nil {
		return domain.OrderHeader{}, false, f.headerErr
	}
	if f.header == nil {
		return domain.OrderHeader{}, false, nil
	}
	return *f.header, true, nil
}

func (f *fakes) Lines(context.Context, cobolnum.Dec) ([]domain.OrderLine, error) {
	f.events = append(f.events, "lines")
	return f.lines, f.linesErr
}

func (f *fakes) CustomerName(_ context.Context, c rpgops.Char) (rpgops.Char, bool, error) {
	f.events = append(f.events, "customer")
	if f.customerErr != nil {
		return rpgops.Char{}, false, f.customerErr
	}
	n, ok := f.customers[c.Trimmed()]
	if !ok {
		// a CHAIN that misses leaves the previous field content behind
		stale, _ := rpgops.NewChar(40, "STALE")
		return stale, false, nil
	}
	name, err := rpgops.NewChar(40, n)
	return name, true, err
}

func (f *fakes) ProductName(_ context.Context, p cobolnum.Dec) (rpgops.Char, bool, error) {
	f.productCalls++
	if f.productErr != nil {
		return rpgops.Char{}, false, f.productErr
	}
	n, ok := f.products[p.Plain()]
	if !ok {
		stale, _ := rpgops.NewChar(40, "STALE")
		return stale, false, nil
	}
	name, err := rpgops.NewChar(40, n)
	return name, true, err
}

func (f *fakes) Write(_ context.Context, _ cobolnum.Dec, doc []byte) error {
	f.writes++
	if f.outputErr != nil {
		return f.outputErr
	}
	f.written = doc
	return nil
}

func (f *fakes) service() *Service { return NewService(f, f, f, f, f) }

func d(t *testing.T, digits, scale int, s string) cobolnum.Dec {
	t.Helper()
	p, err := rpgops.NewPic(digits, scale)
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func ch(t *testing.T, n int, s string) rpgops.Char {
	t.Helper()
	c, err := rpgops.NewChar(n, s)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func header(t *testing.T, ohodat, freight string) *domain.OrderHeader {
	return &domain.OrderHeader{
		Order: d(t, 7, 0, "1001"), Customer: ch(t, 5, "C0001"), OrderDate: d(t, 7, 0, ohodat),
		Freight: d(t, 7, 2, freight), ShipName: ch(t, 40, "Ship Name Inc"), ShipAddress: ch(t, 60, "12 Dock Road"),
		ShipCity: ch(t, 15, "Portsmouth"), ShipPostal: ch(t, 10, "PO1 2AB"), ShipCountry: ch(t, 15, "UK"),
	}
}

func line(t *testing.T, n, prod int, qty, price, disc string) domain.OrderLine {
	return domain.OrderLine{
		Line: d(t, 3, 0, strconv.Itoa(n)), Product: d(t, 5, 0, strconv.Itoa(prod)), Quantity: d(t, 5, 0, qty),
		Price: d(t, 9, 2, price), Discount: d(t, 3, 2, disc),
	}
}

func records(t *testing.T, doc []byte) []string {
	t.Helper()
	text := strings.ReplaceAll(string(doc), "\f", "")
	if !strings.HasSuffix(text, "\n") {
		t.Fatal("document does not end with a record end")
	}
	recs := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, r := range recs {
		if len(r) != 132 {
			t.Fatalf("record %d is %d characters, want 132 (trailing blanks kept)", i+1, len(r))
		}
	}
	return recs
}

func base(t *testing.T) *fakes {
	return &fakes{
		company:   "ACME TRADING",
		header:    header(t, "1991231", "12.50"),
		customers: map[string]string{"C0001": "Customer One Ltd"},
		products:  map[string]string{"10": "Widget", "20": "Gadget"},
		lines: []domain.OrderLine{
			line(t, 1, 10, "3", "10.00", "0.15"),
			line(t, 2, 20, "7", "19.99", "0.05"),
		},
	}
}

func TestPrintInvoice_OK(t *testing.T) {
	f := base(t)
	res, err := f.service().PrintInvoice(context.Background(), 1001)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != domain.StatusPrinted || res.Order != 1001 {
		t.Fatalf("result %+v", res)
	}
	recs := records(t, f.written)
	if len(recs) != 16 {
		t.Fatalf("records %d", len(recs))
	}
	if got := recs[0][:40]; got != "ACME TRADING                            " {
		t.Fatalf("company %q", got)
	}
	if recs[0][57:70] != "I N V O I C E" || recs[0][72:76] != "PAGE" || recs[0][76:80] != "   1" {
		t.Fatalf("title line %q", recs[0])
	}
	if recs[1] != strings.Repeat(" ", 132) {
		t.Fatal("line 2 must be blank (space after 2)")
	}
	l3 := recs[2]
	if l3[2:10] != "ORDER NO" || strings.TrimSpace(l3[10:19]) != "1001" || l3[26:30] != "DATE" || l3[32:40] != "12/31/99" ||
		l3[47:55] != "CUSTOMER" || l3[56:61] != "C0001" {
		t.Fatalf("order line %q", l3)
	}
	l5 := recs[4]
	if l5[3:10] != "SOLD TO" || strings.TrimSpace(l5[12:52]) != "Customer One Ltd" || l5[56:63] != "SHIP TO" || strings.TrimSpace(l5[64:104]) != "Ship Name Inc" {
		t.Fatalf("sold to line %q", l5)
	}
	if strings.TrimSpace(recs[5][44:104]) != "12 Dock Road" {
		t.Fatalf("ship address %q", recs[5])
	}
	l7 := recs[6]
	if strings.TrimSpace(l7[64:79]) != "Portsmouth" || strings.TrimSpace(l7[80:90]) != "PO1 2AB" || strings.TrimSpace(l7[91:106]) != "UK" {
		t.Fatalf("ship city line %q", l7)
	}
	if !strings.Contains(recs[8], "DESCRIPTION") || recs[8][90:96] != "AMOUNT" {
		t.Fatalf("column heads %q", recs[8])
	}
	d1, d2 := recs[10], recs[11]
	if strings.TrimSpace(d1[1:4]) != "1" || strings.TrimSpace(d1[6:11]) != "10" || strings.TrimSpace(d1[13:53]) != "Widget" ||
		d1[55:61] != "     3" || strings.TrimSpace(d1[62:74]) != "10.00" || d1[76:80] != " .15" || strings.TrimSpace(d1[81:96]) != "25.50" {
		t.Fatalf("detail 1 %q", d1)
	}
	if strings.TrimSpace(d2[1:4]) != "2" || strings.TrimSpace(d2[13:53]) != "Gadget" || strings.TrimSpace(d2[62:74]) != "19.99" ||
		d2[76:80] != " .05" || strings.TrimSpace(d2[81:96]) != "132.93" || d2[95] != '3' {
		t.Fatalf("detail 2 %q", d2)
	}
	if recs[12] != strings.Repeat(" ", 132) {
		t.Fatal("space before 1 of the first TOTL record")
	}
	tot := recs[13]
	if strings.TrimSpace(tot[:80]) != "MERCHANDISE" || strings.TrimSpace(tot[81:96]) != "158.43" {
		t.Fatalf("merchandise %q", tot)
	}
	if strings.TrimSpace(recs[14][:80]) != "FREIGHT" || strings.TrimSpace(recs[14][81:96]) != "12.50" {
		t.Fatalf("freight %q", recs[14])
	}
	if strings.TrimSpace(recs[15][:80]) != "TOTAL DUE" || strings.TrimSpace(recs[15][81:96]) != "170.93" {
		t.Fatalf("total %q", recs[15])
	}
	if strings.Contains(string(f.written), "\f") {
		t.Fatal("a one-page invoice has no form feed")
	}
}

func TestPrintInvoice_SourceOrder(t *testing.T) {
	f := base(t)
	if _, err := f.service().PrintInvoice(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
	want := "company,header,customer,lines"
	if got := strings.Join(f.events, ","); got != want {
		t.Fatalf("order of reads %s, want %s", got, want)
	}
}

func TestPrintInvoice_NetPriceRoundedBeforeQuantity(t *testing.T) {
	f := base(t)
	// 0.10 * 0.95 = 0.095: (H) rounds the net price to 0.10, so 100 pieces are 10.00 (not 9.50 or 9.00)
	f.lines = []domain.OrderLine{line(t, 1, 10, "100", "0.10", "0.05")}
	if _, err := f.service().PrintInvoice(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
	recs := records(t, f.written)
	if strings.TrimSpace(recs[10][81:96]) != "10.00" {
		t.Fatalf("extended %q", recs[10])
	}
}

func TestPrintInvoice_OrderNotFound(t *testing.T) {
	f := base(t)
	f.header = nil
	res, err := f.service().PrintInvoice(context.Background(), 1001)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != domain.StatusOrderNotFound || res.Order != 1001 {
		t.Fatalf("result %+v", res)
	}
	if f.writes != 0 {
		t.Fatal("no output document when nothing is printed")
	}
	for _, e := range f.events {
		if e == "customer" || e == "lines" {
			t.Fatalf("read after the failed CHAIN: %v", f.events)
		}
	}
}

func TestPrintInvoice_CustomerMissingPrintsBlankName(t *testing.T) {
	f := base(t)
	f.customers = map[string]string{}
	if _, err := f.service().PrintInvoice(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
	recs := records(t, f.written)
	if strings.TrimSpace(recs[4][11:52]) != "" || strings.Contains(recs[4], "STALE") {
		t.Fatalf("sold-to name must be blank: %q", recs[4])
	}
}

func TestPrintInvoice_ProductMissingPrintsBlankDescription(t *testing.T) {
	f := base(t)
	f.products = map[string]string{"10": "Widget"}
	if _, err := f.service().PrintInvoice(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
	recs := records(t, f.written)
	if strings.TrimSpace(recs[11][13:53]) != "" || strings.Contains(recs[11], "STALE") {
		t.Fatalf("description must be blank: %q", recs[11])
	}
	if strings.TrimSpace(recs[11][81:96]) != "132.93" {
		t.Fatalf("a missing product still prices the line: %q", recs[11])
	}
}

func TestPrintInvoice_ProductReadOncePerDistinctKey(t *testing.T) {
	f := base(t)
	f.lines = []domain.OrderLine{
		line(t, 1, 10, "1", "1.00", "0.00"), line(t, 2, 10, "1", "1.00", "0.00"),
		line(t, 3, 20, "1", "1.00", "0.00"), line(t, 4, 10, "1", "1.00", "0.00"), line(t, 5, 99, "1", "1.00", "0.00"),
		line(t, 6, 99, "1", "1.00", "0.00"),
	}
	if _, err := f.service().PrintInvoice(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
	if f.productCalls != 3 {
		t.Fatalf("product reads %d, want 3 (one per distinct product)", f.productCalls)
	}
}

func TestPrintInvoice_NoLines(t *testing.T) {
	f := base(t)
	f.lines = nil
	if _, err := f.service().PrintInvoice(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
	recs := records(t, f.written)
	if len(recs) != 14 {
		t.Fatalf("records %d", len(recs))
	}
	if strings.TrimSpace(recs[11][81:96]) != ".00" || strings.TrimSpace(recs[13][81:96]) != "12.50" {
		t.Fatalf("totals %q / %q", recs[11], recs[13])
	}
}

func TestPrintInvoice_ZeroDiscountAndZeroFreight(t *testing.T) {
	f := base(t)
	f.header = header(t, "1991231", "0")
	f.lines = []domain.OrderLine{line(t, 1, 10, "2", "5.25", "0.00")}
	if _, err := f.service().PrintInvoice(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
	recs := records(t, f.written)
	if recs[10][76:80] != " .00" || strings.TrimSpace(recs[10][81:96]) != "10.50" {
		t.Fatalf("detail %q", recs[10])
	}
	if strings.TrimSpace(recs[13][81:96]) != ".00" || strings.TrimSpace(recs[14][81:96]) != "10.50" {
		t.Fatalf("freight/total %q %q", recs[13], recs[14])
	}
}

func TestPrintInvoice_PageOverflow(t *testing.T) {
	// the first detail prints on line 11 and the overflow line is 60: the 50th detail
	// sets *INOF, so a 51st detail starts page 2 with the headings.
	for _, tc := range []struct {
		n     int
		pages int
	}{{49, 1}, {50, 1}, {51, 2}} {
		f := base(t)
		f.lines = nil
		for i := 1; i <= tc.n; i++ {
			f.lines = append(f.lines, line(t, i, 10, "1", "1.00", "0.00"))
		}
		if _, err := f.service().PrintInvoice(context.Background(), 1001); err != nil {
			t.Fatal(err)
		}
		pages := strings.Split(string(f.written), "\f")
		if len(pages) != tc.pages {
			t.Fatalf("n=%d: %d pages, want %d", tc.n, len(pages), tc.pages)
		}
		if tc.pages == 2 {
			p2 := records(t, []byte(pages[1]))
			if p2[0][72:80] != "PAGE   2" || !strings.HasPrefix(p2[0], "ACME TRADING") {
				t.Fatalf("page 2 heading %q", p2[0])
			}
			if strings.TrimSpace(p2[10][1:4]) != "51" {
				t.Fatalf("detail 51 must open the details of page 2: %q", p2[10])
			}
			if strings.TrimSpace(p2[12][81:96]) != "51.00" {
				t.Fatalf("merchandise %q", p2[13])
			}
		}
	}
}

func TestPrintInvoice_DateConversion(t *testing.T) {
	for _, tc := range []struct{ ohodat, want string }{
		{"1991231", "123199"}, // 1999-12-31
		{"1000101", "010100"}, // 2000-01-01: century boundary
		{"0991231", "123199"}, // 1999 in a C=0 date
		{"1010215", "021501"}, // 2001-02-15
	} {
		got, err := invoiceDate(d(t, 7, 0, tc.ohodat))
		if err != nil {
			t.Fatal(err)
		}
		if got.Cmp(d(t, 6, 0, tc.want)) != 0 {
			t.Errorf("OHODAT %s: WDATE %s, want %s", tc.ohodat, got.Plain(), tc.want)
		}
	}
	f := base(t)
	f.header = header(t, "1000102", "0")
	if _, err := f.service().PrintInvoice(context.Background(), 1001); err != nil {
		t.Fatal(err)
	}
	if recs := records(t, f.written); recs[2][32:40] != " 1/02/00" {
		t.Fatalf("printed date %q", recs[2][32:40])
	}
}

func TestPrintInvoice_InvalidOrder(t *testing.T) {
	for _, pord := range []int32{0, -5, 10000000} {
		f := base(t)
		_, err := f.service().PrintInvoice(context.Background(), pord)
		if !domainerr.Is(err, domainerr.InvalidArgument) {
			t.Fatalf("pord %d: %v", pord, err)
		}
		if !strings.Contains(err.Error(), "1 to 9999999") {
			t.Fatalf("the message must state the range: %v", err)
		}
		if len(f.events) != 0 {
			t.Fatalf("pord %d read the store", pord)
		}
	}
	f := base(t)
	if _, err := f.service().PrintInvoice(context.Background(), 9999999); err != nil {
		t.Fatalf("the largest order number is valid: %v", err)
	}
}

func TestPrintInvoice_ErrorPaths(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]func(*fakes){
		"company":  func(f *fakes) { f.companyErr = boom },
		"area":     func(f *fakes) { f.companyErr = rpgops.ErrDataAreaLength },
		"header":   func(f *fakes) { f.headerErr = boom },
		"customer": func(f *fakes) { f.customerErr = boom },
		"lines":    func(f *fakes) { f.linesErr = boom },
		"product":  func(f *fakes) { f.productErr = boom },
	}
	for name, mod := range cases {
		f := base(t)
		mod(f)
		_, err := f.service().PrintInvoice(context.Background(), 1001)
		if !domainerr.Is(err, domainerr.Unavailable) {
			t.Errorf("%s: want Unavailable, got %v", name, err)
		}
		if f.writes != 0 {
			t.Errorf("%s: a failed run writes nothing", name)
		}
	}
	f := base(t)
	f.outputErr = boom
	_, err := f.service().PrintInvoice(context.Background(), 1001)
	if !domainerr.Is(err, domainerr.Unavailable) || !errors.Is(err, boom) {
		t.Errorf("output: %v", err)
	}
	f = base(t)
	f.headerErr = context.DeadlineExceeded
	_, err = f.service().PrintInvoice(context.Background(), 1001)
	if !errors.Is(err, context.DeadlineExceeded) || domainerr.Is(err, domainerr.Unavailable) {
		t.Errorf("a deadline keeps its identity: %v", err)
	}
	f = base(t)
	f.outputErr = context.Canceled
	_, err = f.service().PrintInvoice(context.Background(), 1001)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("output cancel: %v", err)
	}
}

func TestPrintInvoice_ClassifiedErrorPassesThrough(t *testing.T) {
	f := base(t)
	f.headerErr = domainerr.New(domainerr.InvalidArgument, "bad text")
	_, err := f.service().PrintInvoice(context.Background(), 1001)
	if !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("got %v", err)
	}
}

func TestPrintInvoice_UnprintableTextIsInternal(t *testing.T) {
	// a field that cannot be placed in the record (here: a company that ends past
	// column 132 cannot happen, so provoke the layout error directly)
	r := newRecord()
	r.put(3, "TOO LONG")
	if _, err := r.done(); !errors.Is(err, domain.ErrLineWidth) {
		t.Fatalf("got %v", err)
	}
}
