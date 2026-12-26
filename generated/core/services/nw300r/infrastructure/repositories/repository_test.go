package repositories_test

import (
	"context"
	"errors"
	cobolnum "github.com/RustLangLatam/cobolnum-go"
	"os"
	"strconv"
	"testing"
	"time"

	"milton_prism/core/services/nw300r/domain"
	"milton_prism/core/services/nw300r/infrastructure/repositories"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
)

type fixture struct {
	t      *testing.T
	fake   *db2fake.Fake
	table  db2access.Table
	repo   *repositories.Db2SupplierRepository
	holder *svcruntime.Holder[*db2access.Store]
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
	table, err := repositories.SupplierTable(cfg.Library)
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.Journal(table.Qualified(), true)
	fake.ShuffleUnordered(3)
	ctx, cancel := context.WithCancel(context.Background())
	h := &svcruntime.Holder[*db2access.Store]{}
	h.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, table)
	}, 10*time.Millisecond)
	t.Cleanup(func() { cancel(); _ = h.Close(context.Background()) })
	for i := 0; h.Ready(ctx) != nil; i++ {
		if i > 500 {
			t.Fatal("store never opened")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return &fixture{t: t, fake: fake, table: table, holder: h, repo: repositories.NewDb2SupplierRepository(h, table, cfg.CommitMode)}
}

func (f *fixture) seed(sup int, name, city string) {
	f.t.Helper()
	st, err := f.table.Insert([]db2access.Assign{{Column: "SMSUP#", Value: strconv.Itoa(sup)}, {Column: "SMNAME", Value: name}, {Column: "SMCITY", Value: city}})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.fake.Seed(st); err != nil {
		f.t.Fatal(err)
	}
}

func sup(t *testing.T, n int) cobolnum.Dec {
	t.Helper()
	d, err := domain.SupFromInt(int64(n))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestList_NameOrderPositionAndLimit(t *testing.T) {
	f := newFixture(t, "*CS")
	for i, n := range []string{"Mid", "ZZZ", "1ST", "abc", "ABC", "Mid"} {
		f.seed(i+1, n, "c")
	}
	ctx := context.Background()
	all, err := f.repo.ListByName(ctx, "", 500)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range all {
		got = append(got, e.Name+":"+e.Sup.Plain())
	}
	// EBCDIC: lower case, upper case, digits; equal names in arrival order
	want := []string{"abc:4", "ABC:5", "Mid:1", "Mid:6", "ZZZ:2", "1ST:3"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v want %v", got, want)
		}
	}
	from, err := f.repo.ListByName(ctx, "Mid", 500)
	if err != nil || len(from) != 4 || from[0].Name != "Mid" {
		t.Fatalf("%v %v", from, err)
	}
	two, err := f.repo.ListByName(ctx, "", 2)
	if err != nil || len(two) != 2 {
		t.Fatalf("%v %v", two, err)
	}
	none, err := f.repo.ListByName(ctx, "ZZZZ", 500)
	if err != nil || len(none) != 1 || none[0].Name != "1ST" {
		t.Fatalf("%v %v", none, err)
	}
	if _, err := f.repo.ListByName(ctx, "Price €", 500); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("a character the code page cannot hold: %v", err)
	}
}

func TestGetAndLast_KeyedReadsIgnoreOtherKeys(t *testing.T) {
	f := newFixture(t, "*CS")
	ctx := context.Background()
	if _, found, err := f.repo.Get(ctx, sup(t, 5)); err != nil || found {
		t.Fatalf("empty file: %v %v", found, err)
	}
	if _, found, err := f.repo.Last(ctx); err != nil || found {
		t.Fatalf("empty file: %v %v", found, err)
	}
	f.seed(30, "Thirty", "c")
	f.seed(5, "Five", "Oslo")
	f.seed(12, "Twelve", "c")
	rec, found, err := f.repo.Get(ctx, sup(t, 5))
	if err != nil || !found || rec.Name != "Five" || rec.City != "Oslo" || rec.Sup.Plain() != "5" {
		t.Fatalf("%+v %v %v", rec, found, err)
	}
	if _, found, _ = f.repo.Get(ctx, sup(t, 6)); found {
		t.Fatal("found a record that is not there")
	}
	last, found, err := f.repo.Last(ctx)
	if err != nil || !found || last.Plain() != "30" {
		t.Fatalf("%v %v %v", last, found, err)
	}
}

func TestWrites_InsertDuplicateUpdateAndDeleteGuards(t *testing.T) {
	for _, mode := range []string{"*CS", "*NONE"} {
		f := newFixture(t, mode)
		ctx := context.Background()
		rec := domain.Supplier{Sup: sup(t, 8), Name: "Acme", Cnty: "Chile", Phon: "1"}
		if err := f.repo.Insert(ctx, rec); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if err := f.repo.Insert(ctx, rec); !domainerr.Is(err, domainerr.AlreadyExists) {
			t.Fatalf("%s: duplicate: %v", mode, err)
		}
		bad := rec
		bad.Sup = sup(t, 9)
		bad.Name = "Price €"
		if err := f.repo.Insert(ctx, bad); !domainerr.Is(err, domainerr.InvalidArgument) {
			t.Fatalf("%s: euro: %v", mode, err)
		}
		got, found, err := f.repo.Get(ctx, rec.Sup)
		if err != nil || !found || got.Name != "Acme" || got.Stat != "" {
			t.Fatalf("%s: %+v %v %v", mode, got, found, err)
		}
		now := got
		now.Name = "Acme 2"
		if ok, err := f.repo.Update(ctx, got, now); err != nil || !ok {
			t.Fatalf("%s: update %v %v", mode, ok, err)
		}
		// the image no longer matches: nothing is written
		now.Name = "Acme 3"
		if ok, err := f.repo.Update(ctx, got, now); err != nil || ok {
			t.Fatalf("%s: stale update %v %v", mode, ok, err)
		}
		if g, _, _ := f.repo.Get(ctx, rec.Sup); g.Name != "Acme 2" {
			t.Fatalf("%s: %q", mode, g.Name)
		}
		if ok, err := f.repo.Delete(ctx, got); err != nil || ok {
			t.Fatalf("%s: stale delete %v %v", mode, ok, err)
		}
		cur, _, _ := f.repo.Get(ctx, rec.Sup)
		if ok, err := f.repo.Delete(ctx, cur); err != nil || !ok {
			t.Fatalf("%s: delete %v %v", mode, ok, err)
		}
		if _, found, _ := f.repo.Get(ctx, rec.Sup); found {
			t.Fatalf("%s: still there", mode)
		}
	}
}

func TestErrors_MappedToDomainKinds(t *testing.T) {
	f := newFixture(t, "*CS")
	ctx := context.Background()
	for _, tc := range []struct {
		state string
		code  int
		kind  domainerr.Kind
	}{
		{"57033", -913, domainerr.Aborted},
		{"40001", -911, domainerr.Aborted},
		{"08001", -30080, domainerr.Unavailable},
		{"42000", -104, domainerr.Internal},
	} {
		f.fake.FailQuery(f.table.Qualified(), db2fake.DBError{SQLSTATE: tc.state, SQLCODE: tc.code})
		err := f.repo.Ping(ctx)
		if err == nil {
			t.Fatalf("%s: no error", tc.state)
		}
		if tc.kind == domainerr.Internal {
			if _, ok := errorKind(err); ok {
				t.Fatalf("%s: classified: %v", tc.state, err)
			}
		} else if !domainerr.Is(err, tc.kind) {
			t.Fatalf("%s: %v", tc.state, err)
		}
	}
	// reads fail the same way
	f.fake.FailQuery(f.table.Qualified(), db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, _, err := f.repo.Get(ctx, sup(t, 1)); !domainerr.Is(err, domainerr.Aborted) {
		t.Fatalf("%v", err)
	}
}

func errorKind(err error) (domainerr.Kind, bool) {
	var de *domainerr.Error
	if errors.As(err, &de) {
		return de.Kind, true
	}
	return 0, false
}

func TestErrors_StoreNotConnectedAndTimeout(t *testing.T) {
	table, err := repositories.SupplierTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	cold := repositories.NewDb2SupplierRepository(&svcruntime.Holder[*db2access.Store]{}, table, db2access.CommitCS)
	if err := cold.Ping(context.Background()); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("not connected: %v", err)
	}
	f := newFixture(t, "*CS")
	f.fake.SetLatency(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := f.repo.Ping(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
}
