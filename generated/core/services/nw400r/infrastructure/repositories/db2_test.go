package repositories_test

import (
	"context"
	"testing"

	"github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw400r/domain"
	"milton_prism/core/services/nw400r/infrastructure/repositories"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
)

type staticStore struct{ s *db2access.Store }

func (x staticStore) Do(fn func(*db2access.Store) error) error { return fn(x.s) }

func open(t *testing.T, mode db2access.CommitMode, journaled bool) (*repositories.Db2, *db2fake.Fake, repositories.Tables) {
	t.Helper()
	tables, err := repositories.NewTables("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(tables.Prdmst, tables.Supmst, tables.Codtbl)
	fake.ShuffleUnordered(3)
	if mode != db2access.CommitNone {
		fake.Journal(tables.Prdmst.Qualified(), journaled)
	}
	cfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER", Password: "pw-for-tests", CommitMode: mode, CCSID: 37}
	store, err := db2access.Open(context.Background(), ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, tables.Prdmst)
	if err != nil {
		if journaled || mode == db2access.CommitNone {
			t.Fatal(err)
		}
		return nil, fake, tables
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := repositories.New(staticStore{store}, tables, cfg, "NWLEGDTA")
	if err != nil {
		t.Fatal(err)
	}
	return repo, fake, tables
}

func price(t *testing.T, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := cobolnum.Pic{Digits: 9, Scale: 2, Signed: true}.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func sample(t *testing.T, prd int64) domain.Product {
	return domain.Product{Prd: prd, Name: "Chai", Sup: 7, Catg: 7, Qpu: "10 boxes", Pric: price(t, "18.00"), Stck: 39, Onor: 0, Rolv: 5, Disc: "N"}
}

func TestWritesUnderEveryCommitModeAndConflictRule(t *testing.T) {
	for _, mode := range []db2access.CommitMode{db2access.CommitNone, db2access.CommitCS, db2access.CommitAll} {
		t.Run(string(mode), func(t *testing.T) {
			ctx := context.Background()
			repo, fake, _ := open(t, mode, true)
			if err := repo.Insert(ctx, sample(t, 1)); err != nil {
				t.Fatal(err)
			}
			if err := repo.Insert(ctx, sample(t, 1)); !domainerr.Is(err, domainerr.AlreadyExists) { // 23505 / -803
				t.Fatalf("duplicate: %v", err)
			}
			shown, found, err := repo.Get(ctx, 1)
			if err != nil || !found || shown.Pric.Plain() != "18.00" || shown.Catg != 7 {
				t.Fatalf("%+v %v %v", shown, found, err)
			}
			if _, found, _ := repo.Get(ctx, 2); found {
				t.Fatal("found a key that is not there")
			}
			upd := shown
			upd.Stck, upd.Pric = 40, price(t, "19.99")
			if ok, err := repo.Update(ctx, shown, upd); err != nil || !ok {
				t.Fatalf("%v %v", ok, err)
			}
			// the image is stale now: nothing is written, nothing is deleted
			upd.Stck = 41
			if ok, err := repo.Update(ctx, shown, upd); err != nil || ok {
				t.Fatalf("stale update: %v %v", ok, err)
			}
			if ok, err := repo.Delete(ctx, shown); err != nil || ok {
				t.Fatalf("stale delete: %v %v", ok, err)
			}
			cur, _, _ := repo.Get(ctx, 1)
			if cur.Stck != 40 || cur.Pric.Plain() != "19.99" {
				t.Fatalf("%+v", cur)
			}
			if ok, err := repo.Delete(ctx, cur); err != nil || !ok {
				t.Fatalf("%v %v", ok, err)
			}
			if _, found, _ := repo.Get(ctx, 1); found {
				t.Fatal("still there")
			}
			if mode == db2access.CommitNone && fake.Commits() != 0 {
				t.Fatal("commit under *NONE")
			}
		})
	}
}

func TestPageSkipsAndKeepsKeyOrder(t *testing.T) {
	ctx := context.Background()
	repo, _, _ := open(t, db2access.CommitCS, true)
	for i, n := range []string{"d", "B", "a", "C", "1"} {
		p := sample(t, int64(i+1))
		p.Name = n
		if err := repo.Insert(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := repo.Page(ctx, "", 1, 3) // EBCDIC: a d B C 1
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		got = append(got, r.Name[:1])
	}
	if len(got) != 3 || got[0] != "d" || got[1] != "B" || got[2] != "C" {
		t.Fatalf("%q", got)
	}
	if rows, err := repo.Page(ctx, "", 9, 3); err != nil || len(rows) != 0 {
		t.Fatalf("%v %v", rows, err)
	}
	if rows, _ := repo.Page(ctx, "C", 0, 12); len(rows) != 2 {
		t.Fatalf("from C: %d", len(rows))
	}
}

func TestPageLimitAboveMaxLimitIsResourceExhausted(t *testing.T) {
	ctx := context.Background()
	repo, _, _ := open(t, db2access.CommitCS, true)
	if _, err := repo.Page(ctx, "", db2access.DefaultMaxLimit, 12); !domainerr.Is(err, domainerr.ResourceExhausted) {
		t.Fatalf("%v", err)
	}
}

func TestLookups(t *testing.T) {
	ctx := context.Background()
	repo, fake, tables := open(t, db2access.CommitCS, true)
	sup, err := tables.Supmst.Insert([]db2access.Assign{{Column: "SMSUP#", Value: "7"}, {Column: "SMNAME", Value: "Acme"}})
	if err != nil || fake.Seed(sup) != nil {
		t.Fatal(err)
	}
	cod, err := tables.Codtbl.Insert([]db2access.Assign{{Column: "CTTYPE", Value: "CAT"}, {Column: "CTCODE", Value: "007"}, {Column: "CTDESC", Value: "Beverages"}})
	if err != nil || fake.Seed(cod) != nil {
		t.Fatal(err)
	}
	other, _ := tables.Codtbl.Insert([]db2access.Assign{{Column: "CTTYPE", Value: "REG"}, {Column: "CTCODE", Value: "008"}, {Column: "CTDESC", Value: "Region"}})
	_ = fake.Seed(other)
	if n, ok, err := repo.SupplierName(ctx, 7); err != nil || !ok || n[:4] != "Acme" {
		t.Fatalf("%q %v %v", n, ok, err)
	}
	if _, ok, err := repo.SupplierName(ctx, 8); err != nil || ok {
		t.Fatal(ok, err)
	}
	if d, ok, err := repo.CategoryDesc(ctx, "007       "); err != nil || !ok || d[:9] != "Beverages" {
		t.Fatalf("%q %v %v", d, ok, err)
	}
	if _, ok, _ := repo.CategoryDesc(ctx, "008       "); ok { // the REG table has code 008, CAT has not
		t.Fatal("type not part of the key")
	}
}

func TestUnjournaledTableRefusesToOpenUnderCommitControl(t *testing.T) {
	repo, _, _ := open(t, db2access.CommitCS, false)
	if repo != nil {
		t.Fatal("opened with an unjournaled written table")
	}
}

func TestDataAreaPeekAndNext(t *testing.T) {
	ctx := context.Background()
	repo, fake, _ := open(t, db2access.CommitCS, true)
	if _, err := repo.Peek(ctx); err == nil { // the area does not exist
		t.Fatal("no error for a missing data area")
	}
	if err := fake.DeclareDataArea("NWLEGDTA", "NWNXTPRD", 5, 0, "00041"); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.Peek(ctx); err != nil || n != 41 {
		t.Fatalf("%d %v", n, err)
	}
	if n, err := repo.Next(ctx); err != nil || n != 42 {
		t.Fatalf("%d %v", n, err)
	}
	if n, _ := repo.Peek(ctx); n != 42 {
		t.Fatalf("%d", n)
	}
}

func TestHolderNotConnectedIsUnavailable(t *testing.T) {
	tables, _ := repositories.NewTables("NWLIB")
	var h svcruntime.Holder[*db2access.Store] // never started
	repo, err := repositories.New(&h, tables, db2access.Config{CommitMode: db2access.CommitNone}, "NWLEGDTA")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.Get(context.Background(), 1); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("%v", err)
	}
	if err := repo.Ping(context.Background()); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("%v", err)
	}
	if _, err := repo.Next(context.Background()); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("%v", err)
	}
}
