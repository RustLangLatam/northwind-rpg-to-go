package application_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw600r/application"
	"milton_prism/core/services/nw600r/domain"
	"milton_prism/core/services/nw600r/ports"
)

func dec(p cobolnum.Pic, s string) domain.Dec {
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		panic(err)
	}
	return d
}

type stockUpdate struct{ product, old, next string }

// fakeRepo is an in-memory ports.Repository.
type fakeRepo struct {
	customers map[string]domain.Customer
	employees map[string]domain.Employee
	ship      map[string]string
	products  map[string]domain.Product
	next      string // value of NXTORD after the ADD
	nextErr   error

	chains   int // product reads outside a unit of work
	headers  []domain.OrderHeader
	lines    []domain.OrderLine
	stock    []stockUpdate
	conflict bool
	writes   int
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		customers: map[string]domain.Customer{
			"ACME": {Name: "Acme Corp", Address: "1 Main St", City: "Springfield", Region: "IL", Postal: "62701", Country: "USA"},
		},
		employees: map[string]domain.Employee{"7": {First: "Anna", Last: "Smith"}},
		ship:      map[string]string{"1": "Speedy Express"},
		products: map[string]domain.Product{
			"100": {Name: "Widget", Price: dec(domain.PicPrice, "10.00"), Stock: dec(domain.PicStock, "50")},
			"200": {Name: "Gadget Deluxe Edition With Long Name", Price: dec(domain.PicPrice, "3.33"), Stock: dec(domain.PicStock, "5")},
		},
		next: "124",
	}
}

func (r *fakeRepo) Customer(_ context.Context, key string) (domain.Customer, bool, error) {
	c, ok := r.customers[key]
	return c, ok, nil
}

func (r *fakeRepo) Employee(_ context.Context, n domain.Dec) (domain.Employee, bool, error) {
	e, ok := r.employees[n.Plain()]
	return e, ok, nil
}

func (r *fakeRepo) ShipVia(_ context.Context, code string) (string, bool, error) {
	d, ok := r.ship[code]
	return d, ok, nil
}

func (r *fakeRepo) Product(_ context.Context, n domain.Dec) (domain.Product, bool, error) {
	r.chains++
	p, ok := r.products[n.Plain()]
	return p, ok, nil
}

func (r *fakeRepo) NextOrder(context.Context) (domain.Dec, error) {
	if r.nextErr != nil {
		return domain.Dec{}, r.nextErr
	}
	return dec(domain.PicOrd, r.next), nil
}

func (r *fakeRepo) Write(_ context.Context, fn func(ports.UnitOfWork) error) error {
	r.writes++
	return fn(&fakeUnit{r: r})
}

func (r *fakeRepo) Invoice(context.Context, domain.Dec) (domain.InvoiceData, bool, error) {
	return domain.InvoiceData{}, false, nil
}

type fakeUnit struct{ r *fakeRepo }

func (u *fakeUnit) InsertHeader(_ context.Context, h domain.OrderHeader) error {
	u.r.headers = append(u.r.headers, h)
	return nil
}

func (u *fakeUnit) InsertLine(_ context.Context, l domain.OrderLine) error {
	u.r.lines = append(u.r.lines, l)
	return nil
}

func (u *fakeUnit) Product(_ context.Context, n domain.Dec) (domain.Product, bool, error) {
	p, ok := u.r.products[n.Plain()]
	return p, ok, nil
}

func (u *fakeUnit) UpdateStock(_ context.Context, n, old, next domain.Dec) (bool, error) {
	if u.r.conflict {
		return false, nil
	}
	p := u.r.products[n.Plain()]
	if p.Stock.Cmp(old) != 0 {
		return false, nil
	}
	p.Stock = next
	u.r.products[n.Plain()] = p
	u.r.stock = append(u.r.stock, stockUpdate{n.Plain(), old.Plain(), next.Plain()})
	return true, nil
}

type fakePrinter struct {
	orders []string
	err    error
}

func (p *fakePrinter) Print(_ context.Context, order domain.Dec) ([]domain.Spool, error) {
	if p.err != nil {
		return nil, p.err
	}
	p.orders = append(p.orders, order.Plain())
	return []domain.Spool{{Program: "NW620R", Name: "NWINVOICE", Records: 12}}, nil
}

var errPrinter = errors.New("printer down")

// 25 December 2026 in the source system's zone.
func fixedNow() time.Time { return time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC) }

func newService(t *testing.T) (*application.Service, *fakeRepo, *fakePrinter) {
	t.Helper()
	desc, err := os.ReadFile("../screens/nw600r.descriptor.json")
	if err != nil {
		t.Fatal(err)
	}
	repo, pr := newFakeRepo(), &fakePrinter{}
	svc, err := application.New(application.Config{
		Repo: repo, Printer: pr, Now: fixedNow,
		User: func(context.Context) string { return "OPERATOR1234" }, Descriptor: desc,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc, repo, pr
}

// hdr is a complete HDRREC input; override replaces fields.
func hdr(override map[string]string) map[string]string {
	m := map[string]string{
		"h1cust": "ACME", "h1emp": "7", "h1odat": "122526", "h1rdat": "0", "h1shpv": "1", "h1frt": "5.00",
		"h1snam": "", "h1sadr": "", "h1scty": "", "h1sreg": "", "h1spst": "", "h1scnt": "",
	}
	for k, v := range override {
		m[k] = v
	}
	return m
}

// lin is a complete LINREC input: every field zero, print N, with overrides.
func lin(override map[string]string) map[string]string {
	m := map[string]string{"l0prt": "N"}
	for i := 1; i <= 10; i++ {
		n := string(rune('0'+i/10)) + string(rune('0'+i%10))
		m["lprd"+n], m["lqty"+n], m["lprc"+n], m["ldsc"+n] = "0", "0", "0", "0"
	}
	for k, v := range override {
		m[k] = v
	}
	return m
}

// toLines walks the happy path to LINREC.
func toLines(t *testing.T, svc *application.Service, hdrOverride map[string]string) application.Result {
	t.Helper()
	res, err := svc.Start()
	if err != nil {
		t.Fatal(err)
	}
	res, err = svc.Header(context.Background(), res.State, domain.KeyEnter, hdr(hdrOverride))
	if err != nil {
		t.Fatal(err)
	}
	if res.Next != domain.FormatLines {
		t.Fatalf("next %q, message %q", res.Next, res.Order.H1Msg)
	}
	return res
}
