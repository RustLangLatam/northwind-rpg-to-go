package db2_test

import (
	"context"
	"errors"
	"testing"
	"time"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw620r/infrastructure/db2"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	"milton_prism/pkg/rpgops"
)

type env struct {
	fake   *db2fake.Fake
	tables db2.Tables
	repo   *db2.Repository
	holder *svcruntime.Holder[*db2access.Store]
}

func newEnv(t *testing.T) *env {
	t.Helper()
	tables, err := db2.NewTables("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(tables.CUSMST, tables.ORDHDR, tables.ORDDTL, tables.PRDMST)
	fake.ShuffleUnordered(7)
	if err := fake.DeclareCharDataArea("NWLEGDTA", "NWCOMP", 40, false, "ACME TRADING"); err != nil {
		t.Fatal(err)
	}
	cfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER",
		Password: "pw-for-tests", CommitMode: db2access.CommitNone, CCSID: 273}
	h := &svcruntime.Holder[*db2access.Store]{}
	h.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg)
	}, 10*time.Millisecond)
	t.Cleanup(func() { _ = h.Close(context.Background()) })
	for tries := 0; h.Ready(context.Background()) != nil; tries++ {
		if tries > 1000 {
			t.Fatal("store did not connect")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return &env{fake: fake, tables: tables, repo: db2.NewRepository(h, tables, "NWLEGDTA"), holder: h}
}

func (e *env) seed(t *testing.T, tbl db2access.Table, kv ...string) {
	t.Helper()
	var as []db2access.Assign
	for i := 0; i < len(kv); i += 2 {
		as = append(as, db2access.Assign{Column: kv[i], Value: kv[i+1]})
	}
	st, err := tbl.Insert(as)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.fake.Seed(st); err != nil {
		t.Fatal(err)
	}
}

func dec(t *testing.T, digits, scale int, s string) cobolnum.Dec {
	t.Helper()
	p, err := rpgops.NewPic(digits, scale)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestCompanyName(t *testing.T) {
	e := newEnv(t)
	c, err := e.repo.CompanyName(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.Len() != 40 || c.Trimmed() != "ACME TRADING" || len(c.String()) != 40 {
		t.Fatalf("company %q", c.String())
	}
}

func TestCompanyNameBlankArea(t *testing.T) {
	e := newEnv(t)
	if err := e.fake.DeclareCharDataArea("NWLEGDTA", "NWCOMP", 40, false, ""); err != nil {
		t.Fatal(err)
	}
	c, err := e.repo.CompanyName(context.Background())
	if err != nil || c.Trimmed() != "" || c.Len() != 40 {
		t.Fatalf("blank area: %q %v", c.String(), err)
	}
}

func TestCompanyNameWrongLength(t *testing.T) {
	e := newEnv(t)
	if err := e.fake.DeclareCharDataArea("NWLEGDTA", "NWCOMP", 30, false, "SHORT"); err != nil {
		t.Fatal(err)
	}
	_, err := e.repo.CompanyName(context.Background())
	if !errors.Is(err, rpgops.ErrDataAreaLength) || rpgops.Status(err) != 411 {
		t.Fatalf("want status 00411, got %v", err)
	}
	if !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("kind: %v", err)
	}
}

func TestCompanyNameMissingArea(t *testing.T) {
	e := newEnv(t)
	r := db2.NewRepository(e.holder, e.tables, "NOLIB")
	if _, err := r.CompanyName(context.Background()); err == nil {
		t.Fatal("a missing data area must fail")
	}
}

func TestHeaderKeyedRead(t *testing.T) {
	e := newEnv(t)
	for _, o := range []string{"10250", "10248", "10249"} {
		e.seed(t, e.tables.ORDHDR, "OHORD#", o, "OHCUST", "C"+o[len(o)-4:], "OHODAT", "1991231", "OHFRT", "12.50",
			"OHSNAM", "Ship "+o, "OHSADR", "1 Main St", "OHSCTY", "Town", "OHSPST", "12345", "OHSCNT", "US")
	}
	h, found, err := e.repo.Header(context.Background(), dec(t, 7, 0, "10249"))
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if h.Order.Plain() != "10249" || h.Customer.Trimmed() != "C0249" || h.Freight.Plain() != "12.50" ||
		h.OrderDate.Plain() != "1991231" || h.ShipName.Trimmed() != "Ship 10249" || h.ShipCountry.Len() != 15 {
		t.Fatalf("header %+v", h)
	}
	_, found, err = e.repo.Header(context.Background(), dec(t, 7, 0, "99999"))
	if err != nil || found {
		t.Fatalf("missing order: found=%v err=%v", found, err)
	}
}

func TestLinesRangeInKeyOrder(t *testing.T) {
	e := newEnv(t)
	for _, r := range [][4]string{{"10248", "3", "30", "5"}, {"10247", "1", "99", "9"}, {"10248", "1", "10", "12"},
		{"10249", "1", "11", "7"}, {"10248", "2", "20", "10"}} {
		e.seed(t, e.tables.ORDDTL, "ODORD#", r[0], "ODLIN#", r[1], "ODPRD#", r[2], "ODQTY", r[3], "ODPRIC", "9.99", "ODDISC", "0.05")
	}
	lines, err := e.repo.Lines(context.Background(), dec(t, 7, 0, "10248"))
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 3 {
		t.Fatalf("lines %d", len(lines))
	}
	for i, want := range []string{"1", "2", "3"} {
		if lines[i].Line.Plain() != want {
			t.Fatalf("line %d is %s", i, lines[i].Line.Plain())
		}
	}
	if lines[0].Product.Plain() != "10" || lines[0].Quantity.Plain() != "12" || lines[0].Price.Plain() != "9.99" || lines[0].Discount.Plain() != "0.05" {
		t.Fatalf("line fields %+v", lines[0])
	}
	none, err := e.repo.Lines(context.Background(), dec(t, 7, 0, "555"))
	if err != nil || len(none) != 0 {
		t.Fatalf("no lines: %v %v", none, err)
	}
}

func TestCustomerAndProductNames(t *testing.T) {
	e := newEnv(t)
	e.seed(t, e.tables.CUSMST, "CMCUST", "C0001", "CMNAME", "Alpha Ltd")
	e.seed(t, e.tables.CUSMST, "CMCUST", "C0002", "CMNAME", "Beta Ltd")
	e.seed(t, e.tables.PRDMST, "PMPRD#", "7", "PMNAME", "Widget")
	e.seed(t, e.tables.PRDMST, "PMPRD#", "8", "PMNAME", "Gadget")
	ctx := context.Background()
	key, _ := rpgops.NewChar(5, "C0002")
	n, found, err := e.repo.CustomerName(ctx, key)
	if err != nil || !found || n.Trimmed() != "Beta Ltd" || n.Len() != 40 {
		t.Fatalf("customer %q %v %v", n.String(), found, err)
	}
	key, _ = rpgops.NewChar(5, "ZZZZZ")
	if _, found, err = e.repo.CustomerName(ctx, key); err != nil || found {
		t.Fatalf("missing customer found=%v err=%v", found, err)
	}
	p, found, err := e.repo.ProductName(ctx, dec(t, 5, 0, "8"))
	if err != nil || !found || p.Trimmed() != "Gadget" {
		t.Fatalf("product %q %v %v", p.String(), found, err)
	}
	if _, found, err = e.repo.ProductName(ctx, dec(t, 5, 0, "9")); err != nil || found {
		t.Fatalf("missing product found=%v err=%v", found, err)
	}
}

func TestStoreFailuresAreUnavailable(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	lock := db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913}
	for _, tbl := range []string{"NWLIB.ORDHDR", "NWLIB.ORDDTL", "NWLIB.CUSMST", "NWLIB.PRDMST"} {
		e.fake.FailQuery(tbl, lock)
	}
	key, _ := rpgops.NewChar(5, "C0001")
	checks := map[string]func() error{
		"header":   func() error { _, _, err := e.repo.Header(ctx, dec(t, 7, 0, "1")); return err },
		"lines":    func() error { _, err := e.repo.Lines(ctx, dec(t, 7, 0, "1")); return err },
		"customer": func() error { _, _, err := e.repo.CustomerName(ctx, key); return err },
		"product":  func() error { _, _, err := e.repo.ProductName(ctx, dec(t, 5, 0, "1")); return err },
		"ping":     func() error { return e.repo.Ping(ctx) },
	}
	for name, f := range checks {
		err := f()
		var dbErr *db2access.Error
		if !domainerr.Is(err, domainerr.Unavailable) || !errors.As(err, &dbErr) || !dbErr.Retryable() {
			t.Errorf("%s: want Unavailable over a retryable db2access error, got %v", name, err)
		}
	}
}

func TestNotRepresentableIsInvalidArgument(t *testing.T) {
	e := newEnv(t)
	e.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: db2access.SQLStateNotRepresentable, SQLCODE: -1})
	key, _ := rpgops.NewChar(5, "C0001")
	_, _, err := e.repo.CustomerName(context.Background(), key)
	if !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("want InvalidArgument, got %v", err)
	}
}

func TestCancelledContextKeepsItsKind(t *testing.T) {
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := e.repo.Header(ctx, dec(t, 7, 0, "1"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

func TestNotReadyBeforeConnect(t *testing.T) {
	tables, _ := db2.NewTables("")
	var h svcruntime.Holder[*db2access.Store]
	r := db2.NewRepository(&h, tables, "NWLEGDTA")
	if err := r.Ping(context.Background()); !errors.Is(err, svcruntime.ErrNotReady) {
		t.Fatalf("ping: %v", err)
	}
	_, _, err := r.Header(context.Background(), dec(t, 7, 0, "1"))
	if !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("header: %v", err)
	}
}

func TestPingOK(t *testing.T) {
	e := newEnv(t)
	if err := e.repo.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}
