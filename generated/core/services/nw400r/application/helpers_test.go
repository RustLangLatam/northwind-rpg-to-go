package application_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw400r/application"
	"milton_prism/core/services/nw400r/domain"
	"milton_prism/core/services/nw400r/infrastructure/repositories"
	"milton_prism/core/services/nw400r/screens"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	"milton_prism/pkg/screenstate"
)

type staticStore struct{ s *db2access.Store }

func (x staticStore) Do(fn func(*db2access.Store) error) error { return fn(x.s) }

type env struct {
	t      *testing.T
	ctx    context.Context
	fake   *db2fake.Fake
	tables repositories.Tables
	repo   *repositories.Db2
	app    *application.Service
	cfg    db2access.Config
}

func testKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i + 1)
	}
	return k
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	tables, err := repositories.NewTables("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(tables.Prdmst, tables.Supmst, tables.Codtbl)
	fake.Journal(tables.Prdmst.Qualified(), true)
	fake.ShuffleUnordered(7)
	if err := fake.DeclareDataArea("NWLEGDTA", "NWNXTPRD", 5, 0, "100"); err != nil {
		t.Fatal(err)
	}
	cfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER", Password: "pw-for-tests",
		CommitMode: db2access.CommitCS, CCSID: 37}
	store, err := db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, tables.Prdmst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := repositories.New(staticStore{store}, tables, cfg, "NWLEGDTA")
	if err != nil {
		t.Fatal(err)
	}
	ss, err := screenstate.New(testKey())
	if err != nil {
		t.Fatal(err)
	}
	app, err := application.New(repo, repo, ss, screens.Descriptor)
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, ctx: ctx, fake: fake, tables: tables, repo: repo, app: app, cfg: cfg}
}

func (e *env) seed(st db2access.Stmt, err error) {
	e.t.Helper()
	if err == nil {
		err = e.fake.Seed(st)
	}
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) product(prd int64, name string, sup, catg int64, pric string, stck int64) {
	e.t.Helper()
	i := func(v int64) string { return strconv.FormatInt(v, 10) }
	e.seed(e.tables.Prdmst.Insert([]db2access.Assign{{Column: "PMPRD#", Value: i(prd)}, {Column: "PMNAME", Value: name},
		{Column: "PMSUP#", Value: i(sup)}, {Column: "PMCATG", Value: i(catg)}, {Column: "PMQPU", Value: "10 boxes"},
		{Column: "PMPRIC", Value: pric}, {Column: "PMSTCK", Value: i(stck)}, {Column: "PMONOR", Value: "0"},
		{Column: "PMROLV", Value: "5"}, {Column: "PMDISC", Value: "N"}}))
}

func (e *env) supplier(sup int64, name string) {
	e.t.Helper()
	e.seed(e.tables.Supmst.Insert([]db2access.Assign{{Column: "SMSUP#", Value: strconv.FormatInt(sup, 10)}, {Column: "SMNAME", Value: name}}))
}

func (e *env) category(code, desc string) {
	e.t.Helper()
	e.seed(e.tables.Codtbl.Insert([]db2access.Assign{{Column: "CTTYPE", Value: "CAT"}, {Column: "CTCODE", Value: code}, {Column: "CTDESC", Value: desc}}))
}

// standard fixture: supplier 7 "Acme", category 7 "Beverages".
func (e *env) base() {
	e.supplier(7, "Acme Foods")
	e.category("007", "Beverages")
}

func (e *env) get(prd int64) (domain.Product, bool) {
	e.t.Helper()
	p, found, err := e.repo.Get(e.ctx, prd)
	if err != nil {
		e.t.Fatal(err)
	}
	return p, found
}

func (e *env) start() application.Outcome {
	e.t.Helper()
	o, err := e.app.Sflctl(e.ctx, application.KeyEnter, "", "")
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

func (e *env) page(o application.Outcome) application.SflrecOut {
	e.t.Helper()
	out, err := e.app.Sflrec(e.ctx, application.SflrecIn{PageToken: o.List.PageToken, State: o.State})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// choose presses Enter on the list with option opt typed on rows of the given products.
func (e *env) choose(o application.Outcome, picks ...application.RowIn) (application.SflrecOut, error) {
	return e.app.Sflrec(e.ctx, application.SflrecIn{Rows: picks, PageToken: o.List.PageToken, State: o.State})
}

func (e *env) mustChoose(o application.Outcome, picks ...application.RowIn) application.Outcome {
	e.t.Helper()
	out, err := e.choose(o, picks...)
	if err != nil {
		e.t.Fatal(err)
	}
	return out.Outcome
}

func names(rows []application.PageRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Name)
	}
	return out
}

func eq(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func kind(err error, want domainerr.Kind) bool { return err != nil && domainerr.Is(err, want) }

func asRefused(err error) (*application.RefusedError, bool) {
	var r *application.RefusedError
	return r, errors.As(err, &r)
}

func dec(t *testing.T, s string) cobolnum.Dec {
	t.Helper()
	p := cobolnum.Pic{Digits: 9, Scale: 2, Signed: true}
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// validDetail is a DTLREC request that passes every edit, for the standard fixture.
func validDetail(state string) application.DetailIn {
	return application.DetailIn{Key: application.KeyEnter, Name: "Chai Tea", Sup: 7, Catg: 7, Qpu: "20 bags",
		Pric: "18.50", Stck: 40, Onor: 3, Rolv: 10, Disc: "N", State: state}
}
