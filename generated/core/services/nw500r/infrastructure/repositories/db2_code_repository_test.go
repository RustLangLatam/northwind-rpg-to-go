package repositories_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"milton_prism/core/services/nw500r/domain"
	"milton_prism/core/services/nw500r/infrastructure/repositories"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
)

type env struct {
	fake  *db2fake.Fake
	table db2access.Table
	repo  *repositories.Db2CodeRepository
	hold  *svcruntime.Holder[*db2access.Store]
}

func newEnv(t *testing.T, mode db2access.CommitMode) *env {
	t.Helper()
	table, err := repositories.NewTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.ShuffleUnordered(7) // no code may rely on row order without ORDER BY
	if mode.Transactional() {
		fake.Journal(table.Qualified(), true)
	}
	cfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER", Password: "pw-for-tests", CommitMode: mode, CCSID: 273}
	hold := &svcruntime.Holder[*db2access.Store]{}
	hold.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, table)
	}, time.Millisecond)
	t.Cleanup(func() { _ = hold.Close(context.Background()) })
	deadline := time.Now().Add(5 * time.Second)
	for hold.Ready(context.Background()) != nil {
		if time.Now().After(deadline) {
			t.Fatal("the store never opened")
		}
		time.Sleep(time.Millisecond)
	}
	return &env{fake: fake, table: table, hold: hold, repo: repositories.NewDb2CodeRepository(hold, mode, table)}
}

func (e *env) seed(t *testing.T, c domain.Code) {
	t.Helper()
	st, err := e.table.Insert([]db2access.Assign{
		{Column: "CTTYPE", Value: c.Type}, {Column: "CTCODE", Value: c.Code}, {Column: "CTDESC", Value: c.Desc},
		{Column: "CTALT1", Value: c.Alt1}, {Column: "CTALT2", Value: c.Alt2}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.fake.Seed(st); err != nil {
		t.Fatal(err)
	}
}

func modes() []db2access.CommitMode {
	return []db2access.CommitMode{db2access.CommitNone, db2access.CommitCS}
}

func trim(s string) string { return strings.TrimRight(s, " ") }

func TestListByType_KeyedAndInEbcdicOrder(t *testing.T) {
	t.Parallel()
	for _, m := range modes() {
		e := newEnv(t, m)
		// Other types and out-of-order codes; abc, ABC and 1ST order differently in EBCDIC and ASCII.
		for _, c := range []domain.Code{
			{Type: "REG", Code: "1ST", Desc: "digit"}, {Type: "SHP", Code: "AAA", Desc: "other type"},
			{Type: "REG", Code: "ABC", Desc: "upper"}, {Type: "DEM", Code: "ABC", Desc: "other type"},
			{Type: "REG", Code: "abc", Desc: "lower"},
		} {
			e.seed(t, c)
		}
		got, err := e.repo.ListByType(context.Background(), "REG", 200)
		if err != nil {
			t.Fatal(err)
		}
		var codes []string
		for _, c := range got {
			if trim(c.Type) != "REG" {
				t.Fatalf("%s leaked: %+v", c.Type, c)
			}
			codes = append(codes, trim(c.Code))
		}
		if strings.Join(codes, ",") != "abc,ABC,1ST" {
			t.Fatalf("mode %s: EBCDIC order is lower case, upper case, digits: %v", m, codes)
		}
		if lim, _ := e.repo.ListByType(context.Background(), "REG", 2); len(lim) != 2 {
			t.Fatalf("limit: %d", len(lim))
		}
		if none, err := e.repo.ListByType(context.Background(), "ZZZ", 200); err != nil || len(none) != 0 {
			t.Fatal(none, err)
		}
	}
}

func TestGetInsertUpdateDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, m := range modes() {
		e := newEnv(t, m)
		e.seed(t, domain.Code{Type: "SHP", Code: "UPS", Desc: "other table same code"})
		if _, found, err := e.repo.Get(ctx, "REG", "UPS"); err != nil || found {
			t.Fatal("keyed by type and code", found, err)
		}
		rec := domain.Code{Type: "REG", Code: "UPS", Desc: "United", Alt1: "a1", Alt2: "a2"}
		if err := e.repo.Insert(ctx, rec); err != nil {
			t.Fatal(err)
		}
		got, found, err := e.repo.Get(ctx, "REG", "UPS")
		if err != nil || !found || trim(got.Desc) != "United" || trim(got.Alt1) != "a1" || trim(got.Alt2) != "a2" {
			t.Fatalf("%+v %v %v", got, found, err)
		}
		// duplicate key: 23505 / -803
		err = e.repo.Insert(ctx, rec)
		if !domainerr.Is(err, domainerr.AlreadyExists) {
			t.Fatalf("duplicate: %v", err)
		}
		n, err := e.repo.UpdateIfUnchanged(ctx, got, "United Parcel", "b1", "b2")
		if err != nil || n != 1 {
			t.Fatal(n, err)
		}
		// the same original image no longer matches: another job changed the record
		n, err = e.repo.UpdateIfUnchanged(ctx, got, "stale", "x", "y")
		if err != nil || n != 0 {
			t.Fatalf("stale update wrote %d rows: %v", n, err)
		}
		cur, _, _ := e.repo.Get(ctx, "REG", "UPS")
		if trim(cur.Desc) != "United Parcel" {
			t.Fatalf("%+v", cur)
		}
		// the other table's record was not touched
		other, _, _ := e.repo.Get(ctx, "SHP", "UPS")
		if trim(other.Desc) != "other table same code" {
			t.Fatalf("%+v", other)
		}
		if n, err := e.repo.Delete(ctx, "REG", "UPS"); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if n, err := e.repo.Delete(ctx, "REG", "UPS"); err != nil || n != 0 {
			t.Fatal(n, err)
		}
		if _, found, _ := e.repo.Get(ctx, "SHP", "UPS"); !found {
			t.Fatal("delete is keyed")
		}
	}
}

func TestWritesUseTheCommitMode(t *testing.T) {
	t.Parallel()
	e := newEnv(t, db2access.CommitCS)
	if err := e.repo.Insert(context.Background(), domain.Code{Type: "REG", Code: "A", Desc: "d"}); err != nil {
		t.Fatal(err)
	}
	if e.fake.Commits() == 0 {
		t.Fatal("a write under *CS runs in a unit of work")
	}
	n := newEnv(t, db2access.CommitNone)
	if err := n.repo.Insert(context.Background(), domain.Code{Type: "REG", Code: "A", Desc: "d"}); err != nil {
		t.Fatal(err)
	}
	if n.fake.Commits() != 0 {
		t.Fatal("no commitment control under *NONE")
	}
}

func TestEuroSignIsRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, m := range modes() {
		e := newEnv(t, m)
		err := e.repo.Insert(ctx, domain.Code{Type: "REG", Code: "E", Desc: "price in €"})
		if !domainerr.Is(err, domainerr.InvalidArgument) {
			t.Fatalf("CCSID 273 has no euro sign: %v", err)
		}
		var dbErr *db2access.Error
		if !errors.As(err, &dbErr) || dbErr.SQLState != db2access.SQLStateNotRepresentable {
			t.Fatalf("PG001 expected: %v", err)
		}
		if _, err := e.repo.UpdateIfUnchanged(ctx, domain.Code{Type: "REG", Code: "E"}, "€", "", ""); !domainerr.Is(err, domainerr.InvalidArgument) {
			t.Fatalf("update: %v", err)
		}
		if got, _ := e.repo.ListByType(ctx, "REG", 10); len(got) != 0 {
			t.Fatal("nothing is written")
		}
	}
}

func TestStoreFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := newEnv(t, db2access.CommitNone)
	e.seed(t, domain.Code{Type: "REG", Code: "A", Desc: "d"})
	q := table(e)
	e.fake.FailQuery(q, db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, err := e.repo.ListByType(ctx, "REG", 10); !domainerr.Is(err, domainerr.Aborted) {
		t.Fatalf("lock timeout is retryable: %v", err)
	}
	e.fake.FailQuery(q, db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
	if _, _, err := e.repo.Get(ctx, "REG", "A"); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("get: %v", err)
	}
	e.fake.FailQuery(q, db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
	if err := e.repo.Ping(ctx); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("ping: %v", err)
	}
	e.fake.FailExec(db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
	if err := e.repo.Insert(ctx, domain.Code{Type: "REG", Code: "B"}); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("insert: %v", err)
	}
	e.fake.FailExec(db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
	if _, err := e.repo.Delete(ctx, "REG", "A"); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("delete: %v", err)
	}
	e.fake.FailExec(db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
	if _, err := e.repo.UpdateIfUnchanged(ctx, domain.Code{Type: "REG", Code: "A"}, "x", "", ""); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("update: %v", err)
	}
}

func table(e *env) string { return e.table.Qualified() }

func TestDeadlineAndNotReady(t *testing.T) {
	t.Parallel()
	e := newEnv(t, db2access.CommitNone)
	e.fake.SetLatency(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := e.repo.ListByType(ctx, "REG", 10); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout path: %v", err)
	}
	// A holder that never connected.
	table, _ := repositories.NewTable("NWLIB")
	r := repositories.NewDb2CodeRepository(&svcruntime.Holder[*db2access.Store]{}, db2access.CommitNone, table)
	if _, err := r.ListByType(context.Background(), "REG", 1); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("not connected: %v", err)
	}
}

func TestTableDeclaration(t *testing.T) {
	t.Parallel()
	tb, err := repositories.NewTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	if tb.Qualified() != "NWLIB.CODTBL" || len(tb.Columns()) != 5 {
		t.Fatalf("%s %d", tb.Qualified(), len(tb.Columns()))
	}
	if len(tb.UniqueKeys()) != 1 || strings.Join(tb.UniqueKeys()[0], ",") != "CTTYPE,CTCODE" {
		t.Fatalf("%v", tb.UniqueKeys())
	}
}
