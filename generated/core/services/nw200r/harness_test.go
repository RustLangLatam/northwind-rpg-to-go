package nw200r_test

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"milton_prism/core/services/nw200r/application"
	"milton_prism/core/services/nw200r/domain"
	grpchandlers "milton_prism/core/services/nw200r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw200r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	"milton_prism/pkg/screenstate"

	"github.com/prometheus/client_golang/prometheus"
)

// env is one service over an in-memory Db2.
type env struct {
	t      *testing.T
	fake   *db2fake.Fake
	tables repositories.Tables
	repo   *repositories.Employees
	app    *application.Service
	h      *grpchandlers.Handler
	desc   []byte
	cfg    screenstate.Config
	store  svcruntime.Holder[*db2access.Store]
}

func newEnv(t *testing.T, mode db2access.CommitMode) *env {
	t.Helper()
	desc, err := os.ReadFile("screens/nw200r.descriptor.json")
	if err != nil {
		t.Fatal(err)
	}
	tables, err := repositories.NewTables("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(tables.Emp, tables.Note)
	fake.ShuffleUnordered(7)
	if mode.Transactional() {
		fake.Journal(tables.Emp.Qualified(), true)
		fake.Journal(tables.Note.Qualified(), true)
	}
	dbCfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER", Password: "pw-for-tests",
		CommitMode: mode, CCSID: 273}
	e := &env{t: t, fake: fake, tables: tables, desc: desc}
	ctx := context.Background()
	e.store.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, dbCfg, tables.All()...)
	}, time.Millisecond)
	for i := 0; e.store.Ready(ctx) != nil; i++ {
		if i > 2000 {
			t.Fatal("store did not connect")
		}
		time.Sleep(time.Millisecond)
	}
	t.Cleanup(func() { _ = e.store.Close(context.Background()) })
	e.cfg, err = screenstate.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	e.repo = repositories.NewEmployees(&e.store, tables, mode)
	e.app, err = application.NewService(e.repo, e.cfg, desc)
	if err != nil {
		t.Fatal(err)
	}
	e.h, err = grpchandlers.NewHandler(e.app, desc, prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// emp is a seed row.
type emp struct {
	no, lnam, fnam, titl string
	bdat, hdat           string // YYYYMMDD
	rpto                 string
}

func (e *env) seed(rows ...emp) {
	e.t.Helper()
	for _, r := range rows {
		bd, hd, rp := r.bdat, r.hdat, r.rpto
		if bd == "" {
			bd = "0"
		}
		if hd == "" {
			hd = "0"
		}
		if rp == "" {
			rp = "0"
		}
		st, err := e.tables.Emp.Insert([]db2access.Assign{{Column: "EMEMP#", Value: r.no}, {Column: "EMLNAM", Value: r.lnam},
			{Column: "EMFNAM", Value: r.fnam}, {Column: "EMTITL", Value: r.titl}, {Column: "EMBDAT", Value: bd},
			{Column: "EMHDAT", Value: hd}, {Column: "EMRPTO", Value: rp}})
		if err != nil {
			e.t.Fatal(err)
		}
		if err := e.fake.Seed(st); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *env) seedNote(no string, seq int, text string) {
	e.t.Helper()
	st, err := e.tables.Note.Insert([]db2access.Assign{{Column: "ENEMP#", Value: no},
		{Column: "ENSEQ", Value: strconv.Itoa(seq)}, {Column: "ENTEXT", Value: text}})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.fake.Seed(st); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) employee(no string) (domain.Employee, bool) {
	e.t.Helper()
	d, err := domain.Dec(domain.PicEmp, no)
	if err != nil {
		e.t.Fatal(err)
	}
	rec, found, err := e.repo.Get(context.Background(), d)
	if err != nil {
		e.t.Fatal(err)
	}
	return rec, found
}
