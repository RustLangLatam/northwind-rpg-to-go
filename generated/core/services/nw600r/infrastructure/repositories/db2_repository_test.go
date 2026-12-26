package repositories_test

import (
	"context"
	"errors"
	"os"
	"sort"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw600r/domain"
	"milton_prism/core/services/nw600r/infrastructure/printer"
	"milton_prism/core/services/nw600r/infrastructure/repositories"
	"milton_prism/core/services/nw600r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
)

type holder struct{ s *db2access.Store }

func (h holder) Do(fn func(*db2access.Store) error) error { return fn(h.s) }

type env struct {
	repo   *repositories.Repository
	fake   *db2fake.Fake
	tables repositories.Tables
	store  *db2access.Store
}

func dec(t *testing.T, p cobolnum.Pic, s string) domain.Dec {
	t.Helper()
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func setup(t *testing.T, mode string) *env {
	t.Helper()
	t.Setenv("DB2_HOST", "ibmi.example")
	t.Setenv("DB2_LIBRARY", "NWLIB")
	t.Setenv("DB2_USER", "NWUSER")
	t.Setenv("DB2_PASSWORD", "pw-for-tests")
	t.Setenv("DB2_COMMIT_MODE", mode)
	t.Setenv("DB2_CCSID", "273")
	cfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := repositories.NewTables(cfg.Library)
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(tables.All()...)
	fake.ShuffleUnordered(7)
	if cfg.CommitMode.Transactional() {
		for _, w := range tables.Written() {
			fake.Journal(w.Qualified(), true)
		}
	}
	if err := fake.DeclareDataArea("NWLEGDTA", "NWNXTORD", 7, 0, "123"); err != nil {
		t.Fatal(err)
	}
	if err := fake.DeclareCharDataArea("NWLEGDTA", "NWCOMP", 40, false, "Northwind Traders"); err != nil {
		t.Fatal(err)
	}
	store, err := db2access.Open(context.Background(), ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, tables.Written()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo := repositories.New(holder{store}, tables, cfg.CommitMode, repositories.Libraries{OrderNumber: "NWLEGDTA", Company: "NWLEGDTA"})
	return &env{repo: repo, fake: fake, tables: tables, store: store}
}

func (e *env) seed(t *testing.T, tbl db2access.Table, kv map[string]string) {
	t.Helper()
	var set []db2access.Assign
	for k, v := range kv {
		set = append(set, db2access.Assign{Column: k, Value: v})
	}
	st, err := tbl.Insert(set)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.fake.Seed(st); err != nil {
		t.Fatal(err)
	}
}

func (e *env) seedWorld(t *testing.T) {
	// Rows of other keys, out of order, so a missing WHERE or ORDER BY shows.
	e.seed(t, e.tables.Cusmst, map[string]string{"CMCUST": "ZZZ", "CMNAME": "Other"})
	e.seed(t, e.tables.Cusmst, map[string]string{"CMCUST": "ACME", "CMNAME": "Acme Corp", "CMADDR": "1 Main St", "CMCITY": "Springfield", "CMREGN": "IL", "CMPOST": "62701", "CMCNTY": "USA"})
	e.seed(t, e.tables.Cusmst, map[string]string{"CMCUST": "AAA", "CMNAME": "First"})
	e.seed(t, e.tables.Empmst, map[string]string{"EMEMP#": "8", "EMFNAM": "Bob", "EMLNAM": "Jones"})
	e.seed(t, e.tables.Empmst, map[string]string{"EMEMP#": "7", "EMFNAM": "Anna", "EMLNAM": "Smith"})
	e.seed(t, e.tables.Codtbl, map[string]string{"CTTYPE": "DEM", "CTCODE": "1", "CTDESC": "Wrong table"})
	e.seed(t, e.tables.Codtbl, map[string]string{"CTTYPE": "SHP", "CTCODE": "2", "CTDESC": "Federal"})
	e.seed(t, e.tables.Codtbl, map[string]string{"CTTYPE": "SHP", "CTCODE": "1", "CTDESC": "Speedy Express"})
	e.seed(t, e.tables.Prdmst, map[string]string{"PMPRD#": "200", "PMNAME": "Gadget", "PMPRIC": "3.33", "PMSTCK": "5"})
	e.seed(t, e.tables.Prdmst, map[string]string{"PMPRD#": "100", "PMNAME": "Widget", "PMPRIC": "10.00", "PMSTCK": "50"})
}

func TestChains_ReadOnlyTheKeyedRecord(t *testing.T) {
	e := setup(t, "*CS")
	e.seedWorld(t)
	ctx := context.Background()

	c, ok, err := e.repo.Customer(ctx, "ACME")
	if err != nil || !ok || c.Name != "Acme Corp" || c.Address != "1 Main St" || c.Postal != "62701" || c.Country != "USA" {
		t.Fatalf("customer %+v %v %v", c, ok, err)
	}
	if _, ok, err = e.repo.Customer(ctx, "NOPE"); err != nil || ok {
		t.Fatalf("missing customer: %v %v", ok, err)
	}
	emp, ok, err := e.repo.Employee(ctx, dec(t, domain.PicEmp, "7"))
	if err != nil || !ok || emp.First != "Anna" || emp.Last != "Smith" {
		t.Fatalf("employee %+v %v %v", emp, ok, err)
	}
	if _, ok, _ = e.repo.Employee(ctx, dec(t, domain.PicEmp, "9")); ok {
		t.Fatal("employee 9 does not exist")
	}
	d, ok, err := e.repo.ShipVia(ctx, "1")
	if err != nil || !ok || d != "Speedy Express" {
		t.Fatalf("ship via %q %v %v", d, ok, err)
	}
	if _, ok, _ = e.repo.ShipVia(ctx, "9"); ok {
		t.Fatal("ship via 9 does not exist")
	}
	p, ok, err := e.repo.Product(ctx, dec(t, domain.PicPrd, "100"))
	if err != nil || !ok || p.Name != "Widget" || p.Price.Plain() != "10.00" || p.Stock.Plain() != "50" {
		t.Fatalf("product %+v %v %v", p, ok, err)
	}
	if _, ok, _ = e.repo.Product(ctx, dec(t, domain.PicPrd, "101")); ok {
		t.Fatal("product 101 does not exist")
	}
}

func TestChains_StoreFailuresAreClassified(t *testing.T) {
	e := setup(t, "*CS")
	e.seedWorld(t)
	ctx := context.Background()
	e.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, _, err := e.repo.Customer(ctx, "ACME"); !hasKind(err, domainerr.Aborted) {
		t.Fatalf("lock timeout: %v", err)
	}
	e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, _, err := e.repo.Employee(ctx, dec(t, domain.PicEmp, "7")); !hasKind(err, domainerr.Unavailable) {
		t.Fatalf("connection: %v", err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := e.repo.Product(cctx, dec(t, domain.PicPrd, "100")); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
}

func hasKind(err error, k domainerr.Kind) bool {
	kind, _ := domainerr.KindOf(err)
	return err != nil && kind == k
}

func TestNextOrder_IsTheDataAreaAfterTheAdd(t *testing.T) {
	e := setup(t, "*CS")
	ctx := context.Background()
	n, err := e.repo.NextOrder(ctx)
	if err != nil || n.Plain() != "124" {
		t.Fatalf("%v %v", n.Plain(), err)
	}
	if v, _ := e.fake.DataAreaValue("NWLEGDTA", "NWNXTORD"); v != "124" {
		t.Fatalf("data area %s", v)
	}
	if err := e.fake.DeclareDataArea("NWLEGDTA", "NWNXTORD", 7, 0, "9999999"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.repo.NextOrder(ctx); !hasKind(err, domainerr.FailedPrecondition) {
		t.Fatalf("full data area: %v", err)
	}
	if v, _ := e.fake.DataAreaValue("NWLEGDTA", "NWNXTORD"); v != "9999999" {
		t.Fatalf("a full data area is not changed: %s", v)
	}
}

func header(t *testing.T, order, name string) domain.OrderHeader {
	z := func(p cobolnum.Pic) domain.Dec { return dec(t, p, "0") }
	return domain.OrderHeader{
		Order: dec(t, domain.PicOrd, order), Customer: "ACME", Employee: dec(t, domain.PicEmp, "7"),
		OrderDate: dec(t, domain.PicCymd, "1261225"), RequiredDate: z(domain.PicCymd), ShippedDate: z(domain.PicCymd),
		ShipVia: "1", Freight: dec(t, domain.PicFrt, "5.00"), ShipName: name, ShipAddress: "1 Main St",
		ShipCity: "Springfield", ShipRegion: "IL", ShipPostal: "62701", ShipCountry: "USA",
		Total: dec(t, domain.PicTot, "20.33"), Status: "O", EnteredBy: "OPERATOR", EnteredDate: dec(t, domain.PicEntD, "122526"),
	}
}

func line(t *testing.T, order, n, prd string) domain.OrderLine {
	return domain.OrderLine{
		Order: dec(t, domain.PicOrd, order), Line: dec(t, domain.PicLine, n), Product: dec(t, domain.PicPrd, prd),
		Quantity: dec(t, domain.PicQty, "2"), Price: dec(t, domain.PicPrice, "10.00"), Discount: dec(t, domain.PicDisc, "0.15"),
		Extended: dec(t, domain.PicTot, "17.00"),
	}
}

func (e *env) rows(t *testing.T, tbl db2access.Table, col, val string) []db2access.Row {
	t.Helper()
	rows, err := e.store.Query(context.Background(), db2access.Select{Table: tbl, Where: []db2access.Cond{{Column: col, Op: db2access.Eq, Value: val}}, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func writeOrder(ctx context.Context, e *env, t *testing.T, name string) error {
	return e.repo.Write(ctx, func(u ports.UnitOfWork) error {
		if err := u.InsertHeader(ctx, header(t, "123", name)); err != nil {
			return err
		}
		if err := u.InsertLine(ctx, line(t, "123", "1", "100")); err != nil {
			return err
		}
		p, ok, err := u.Product(ctx, dec(t, domain.PicPrd, "100"))
		if err != nil || !ok {
			return errors.Join(err, errors.New("product"))
		}
		next := dec(t, domain.PicStock, "48")
		if ok, err := u.UpdateStock(ctx, dec(t, domain.PicPrd, "100"), p.Stock, next); err != nil || !ok {
			return errors.Join(err, errors.New("stock"))
		}
		return nil
	})
}

func TestWrite_UnitOfWorkUnderCommitModes(t *testing.T) {
	for _, mode := range []string{"*CS", "*NONE"} {
		t.Run(mode, func(t *testing.T) {
			e := setup(t, mode)
			e.seedWorld(t)
			if err := writeOrder(context.Background(), e, t, "Acme Corp"); err != nil {
				t.Fatal(err)
			}
			h := e.rows(t, e.tables.Ordhdr, "OHORD#", "123")
			if len(h) != 1 {
				t.Fatalf("headers %d", len(h))
			}
			total, _ := h[0].Exact("OHTOTL")
			by, _ := h[0].Text("OHENTU")
			if total.Text != "20.33" || by != "OPERATOR  " && by != "OPERATOR" {
				t.Fatalf("OHTOTL %s OHENTU %q", total.Text, by)
			}
			if l := e.rows(t, e.tables.Orddtl, "ODORD#", "123"); len(l) != 1 {
				t.Fatalf("lines %d", len(l))
			}
			p := e.rows(t, e.tables.Prdmst, "PMPRD#", "100")
			stock, _ := p[0].Exact("PMSTCK")
			if stock.Text != "48" {
				t.Fatalf("stock %s", stock.Text)
			}
			other := e.rows(t, e.tables.Prdmst, "PMPRD#", "200")
			if s, _ := other[0].Exact("PMSTCK"); s.Text != "5" {
				t.Fatalf("another product changed: %s", s.Text)
			}
		})
	}
}

func TestWrite_DuplicateOrderRollsBack(t *testing.T) {
	e := setup(t, "*CS")
	e.seedWorld(t)
	ctx := context.Background()
	if err := writeOrder(ctx, e, t, "Acme Corp"); err != nil {
		t.Fatal(err)
	}
	err := e.repo.Write(ctx, func(u ports.UnitOfWork) error {
		if err := u.InsertHeader(ctx, header(t, "124", "Second")); err != nil {
			return err
		}
		return u.InsertHeader(ctx, header(t, "123", "Duplicate"))
	})
	if !hasKind(err, domainerr.AlreadyExists) {
		t.Fatalf("duplicate: %v", err)
	}
	if len(e.rows(t, e.tables.Ordhdr, "OHORD#", "124")) != 0 || e.fake.Rollbacks() == 0 {
		t.Fatal("the unit of work was not rolled back")
	}
}

func TestWrite_StockChangedByAnotherJobWritesNothing(t *testing.T) {
	e := setup(t, "*CS")
	e.seedWorld(t)
	ctx := context.Background()
	var applied bool
	err := e.repo.Write(ctx, func(u ports.UnitOfWork) error {
		var err error
		applied, err = u.UpdateStock(ctx, dec(t, domain.PicPrd, "100"), dec(t, domain.PicStock, "49"), dec(t, domain.PicStock, "47"))
		return err
	})
	if err != nil || applied {
		t.Fatalf("%v %v", applied, err)
	}
	p := e.rows(t, e.tables.Prdmst, "PMPRD#", "100")
	if s, _ := p[0].Exact("PMSTCK"); s.Text != "50" {
		t.Fatalf("stock %s", s.Text)
	}
}

func TestWrite_RefusesACharacterTheCCSIDCannotHold(t *testing.T) {
	e := setup(t, "*CS")
	e.seedWorld(t)
	err := writeOrder(context.Background(), e, t, "Price in €")
	if !hasKind(err, domainerr.InvalidArgument) {
		t.Fatalf("euro sign: %v", err)
	}
	if len(e.rows(t, e.tables.Ordhdr, "OHORD#", "123")) != 0 {
		t.Fatal("a refused write left a header")
	}
}

func TestWrite_UnjournaledTableStopsOpen(t *testing.T) {
	e := setup(t, "*CS")
	e.fake.Journal(e.tables.Ordhdr.Qualified(), false)
	t.Setenv("DB2_COMMIT_MODE", "*CS")
	cfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db2access.Open(context.Background(), ibmi.Driver{Connect: e.fake.ConnectFunc()}, cfg, e.tables.Written()...)
	var dbErr *db2access.Error
	if !errors.As(err, &dbErr) || !dbErr.Journal() {
		t.Fatalf("SQL7008 expected: %v", err)
	}
}

func TestInvoice_ReadsOrderLinesInKeyOrderAndNames(t *testing.T) {
	e := setup(t, "*CS")
	e.seedWorld(t)
	ctx := context.Background()
	h := header(t, "123", "Acme Corp")
	e.seed(t, e.tables.Ordhdr, map[string]string{"OHORD#": "123", "OHCUST": "ACME", "OHODAT": "1261225", "OHFRT": "5.00", "OHSNAM": h.ShipName, "OHSADR": "1 Main St", "OHSCTY": "Springfield", "OHSPST": "62701", "OHSCNT": "USA"})
	e.seed(t, e.tables.Ordhdr, map[string]string{"OHORD#": "124", "OHCUST": "ZZZ", "OHODAT": "1261226"})
	for _, l := range [][3]string{{"123", "3", "200"}, {"124", "1", "100"}, {"123", "1", "100"}, {"123", "2", "999"}} {
		e.seed(t, e.tables.Orddtl, map[string]string{"ODORD#": l[0], "ODLIN#": l[1], "ODPRD#": l[2], "ODQTY": "2", "ODPRIC": "10.00", "ODDISC": "0.15"})
	}
	d, found, err := e.repo.Invoice(ctx, dec(t, domain.PicOrd, "123"))
	if err != nil || !found {
		t.Fatalf("%v %v", found, err)
	}
	var lines, names []string
	for _, l := range d.Lines {
		lines = append(lines, l.Line.Plain())
		names = append(names, l.ProductName)
	}
	if !sort.StringsAreSorted(lines) || len(lines) != 3 || names[0] != "Widget" || names[1] != "" || names[2] != "Gadget" {
		t.Fatalf("lines %v names %v", lines, names)
	}
	if d.CustomerName != "Acme Corp" || d.Company != "Northwind Traders" || d.Header.Freight.Plain() != "5.00" || d.Header.OrderDate.Plain() != "1261225" {
		t.Fatalf("%+v", d)
	}
	if _, found, err = e.repo.Invoice(ctx, dec(t, domain.PicOrd, "999")); err != nil || found {
		t.Fatalf("missing order: %v %v", found, err)
	}
}

func TestPrinter_WritesTheSpooledFileOrNothing(t *testing.T) {
	e := setup(t, "*CS")
	e.seedWorld(t)
	ctx := context.Background()
	e.seed(t, e.tables.Ordhdr, map[string]string{"OHORD#": "123", "OHCUST": "ACME", "OHODAT": "1261225", "OHFRT": "5.00", "OHSNAM": "Acme Corp"})
	e.seed(t, e.tables.Orddtl, map[string]string{"ODORD#": "123", "ODLIN#": "1", "ODPRD#": "100", "ODQTY": "2", "ODPRIC": "10.00", "ODDISC": "0.15"})
	dir := t.TempDir()
	spools, err := printer.New(e.repo, dir).Print(ctx, dec(t, domain.PicOrd, "123"))
	if err != nil || len(spools) != 1 || spools[0].Name != "NWINVOICE" || spools[0].Program != "NW620R" || spools[0].Records != 10 {
		t.Fatalf("%+v %v", spools, err)
	}
	// An order that is not found prints nothing and creates no spooled file.
	spools, err = printer.New(e.repo, dir).Print(ctx, dec(t, domain.PicOrd, "999"))
	if err != nil || len(spools) != 0 {
		t.Fatalf("%+v %v", spools, err)
	}
	if _, err := printer.New(e.repo, "").Print(ctx, dec(t, domain.PicOrd, "123")); !errors.Is(err, printer.ErrNoDirectory) {
		t.Fatalf("%v", err)
	}
}
