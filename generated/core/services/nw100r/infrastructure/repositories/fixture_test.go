package repositories_test

import (
	"context"
	"os"
	"testing"
	"time"

	"milton_prism/core/services/nw100r/domain"
	"milton_prism/core/services/nw100r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
)

type fixture struct {
	repo  *repositories.DB2CustomerRepository
	fake  *db2fake.Fake
	table db2access.Table
	hold  *svcruntime.Holder[*db2access.Store]
}

func newFixture(t *testing.T, mode string) *fixture {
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
	table, err := repositories.NewCusmstTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.ShuffleUnordered(7)
	if cfg.CommitMode.Transactional() {
		fake.Journal(table.Qualified(), true)
	}
	hold := &svcruntime.Holder[*db2access.Store]{}
	hold.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, table)
	}, time.Millisecond)
	t.Cleanup(func() { _ = hold.Close(context.Background()) })
	for i := 0; hold.Ready(context.Background()) != nil; i++ {
		if i > 400 {
			t.Fatal("the fake store did not connect")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return &fixture{repo: repositories.NewDB2CustomerRepository(hold, table, cfg.CommitMode), fake: fake, table: table, hold: hold}
}

func date(t *testing.T, s string) domain.Customer {
	t.Helper()
	d, err := domain.ParseDate(s)
	if err != nil {
		t.Fatal(err)
	}
	return domain.Customer{CrDt: d, ChDt: d}
}

// seed inserts a record straight into the fake, every column set.
func (f *fixture) seed(t *testing.T, c domain.Customer) {
	t.Helper()
	if !c.CrDt.Valid() {
		c.CrDt, c.ChDt = domain.ZeroDate(), domain.ZeroDate()
	}
	st, err := f.table.Insert([]db2access.Assign{
		{Column: "CMCUST", Value: c.Cust}, {Column: "CMNAME", Value: c.Name}, {Column: "CMCONT", Value: c.Cont},
		{Column: "CMTITL", Value: c.Titl}, {Column: "CMADDR", Value: c.Addr}, {Column: "CMCITY", Value: c.City},
		{Column: "CMREGN", Value: c.Regn}, {Column: "CMPOST", Value: c.Post}, {Column: "CMCNTY", Value: c.Cnty},
		{Column: "CMPHON", Value: c.Phon}, {Column: "CMFAX", Value: c.Fax}, {Column: "CMSTAT", Value: c.Stat},
		{Column: "CMCRDT", Value: c.CrDt}, {Column: "CMCHDT", Value: c.ChDt}, {Column: "CMCHUS", Value: c.ChUs},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.fake.Seed(st); err != nil {
		t.Fatal(err)
	}
}
