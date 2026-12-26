package repositories_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"milton_prism/core/services/nw190r/domain"
	"milton_prism/core/services/nw190r/infrastructure/repositories"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
)

type env struct {
	fake  *db2fake.Fake
	table db2access.Table
	repo  *repositories.Db2CustomerRepository
	store *svcruntime.Holder[*db2access.Store]
}

func newEnv(t *testing.T) *env {
	t.Helper()
	table, err := repositories.NewCustomerTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.ShuffleUnordered(7)
	cfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER",
		Password: "pw-for-tests", CommitMode: db2access.CommitNone, CCSID: 273}
	holder := &svcruntime.Holder[*db2access.Store]{}
	holder.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg)
	}, 10*time.Millisecond)
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	deadline := time.Now().Add(5 * time.Second)
	for holder.Ready(context.Background()) != nil {
		if time.Now().After(deadline) {
			t.Fatal("store did not connect")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return &env{fake: fake, table: table, store: holder, repo: repositories.NewDb2CustomerRepository(holder, table)}
}

func (e *env) seed(t *testing.T, cust, name string) {
	t.Helper()
	ins, err := e.table.Insert([]db2access.Assign{{Column: "CMCUST", Value: cust}, {Column: "CMNAME", Value: name}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.fake.Seed(ins); err != nil {
		t.Fatal(err)
	}
}

func names(cs []domain.Customer) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Key+"|"+c.Name[:6])
	}
	return out
}

func TestListFrom_OrderedByNameFromPosition(t *testing.T) {
	e := newEnv(t)
	for i, n := range []string{"Zeta", "Alpha", "Mike", "Bravo", "Mike", "Nov"} {
		e.seed(t, fmt.Sprintf("C%04d", i), n)
	}
	got, err := e.repo.ListFrom(context.Background(), "M", 300)
	if err != nil {
		t.Fatal(err)
	}
	// Names of other keys (Alpha, Bravo) are not read; Mike twice keeps arrival order.
	want := []string{"C0002|Mike  ", "C0004|Mike  ", "C0005|Nov   ", "C0000|Zeta  "}
	if fmt.Sprint(names(got)) != fmt.Sprint(want) {
		t.Fatalf("got %q want %q", names(got), want)
	}
	if len(got[0].Key) != domain.KeyLen || len(got[0].Name) != domain.NameLen {
		t.Fatalf("fields are fixed length: %d %d", len(got[0].Key), len(got[0].Name))
	}
}

func TestListFrom_BlankPositionReadsAll(t *testing.T) {
	e := newEnv(t)
	e.seed(t, "A0001", "Bee")
	e.seed(t, "A0002", "Ant")
	got, err := e.repo.ListFrom(context.Background(), "", 300)
	if err != nil || len(got) != 2 || got[0].Key != "A0002" {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestListFrom_EmptyFile(t *testing.T) {
	e := newEnv(t)
	got, err := e.repo.ListFrom(context.Background(), "", 300)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestListFrom_LimitStopsAtSubfileSize(t *testing.T) {
	e := newEnv(t)
	for i := range domain.SflSize + 5 {
		e.seed(t, fmt.Sprintf("K%04d", i), fmt.Sprintf("Name%04d", i))
	}
	got, err := e.repo.ListFrom(context.Background(), "", domain.SflSize)
	if err != nil || len(got) != domain.SflSize {
		t.Fatalf("got %d rows, err %v", len(got), err)
	}
}

func TestListFrom_NameLongerThanSubfileFieldIsCut(t *testing.T) {
	e := newEnv(t)
	long := "0123456789012345678901234567890123456789"
	e.seed(t, "L0001", long)
	got, err := e.repo.ListFrom(context.Background(), "", 300)
	if err != nil || got[0].Name != long[:domain.NameLen] {
		t.Fatalf("got %q %v", got[0].Name, err)
	}
}

func TestListFrom_EBCDICKeyOrderIsDb2s(t *testing.T) {
	// Lower case sorts before upper case and letters before digits on the host; the
	// read is ordered by Db2, so Go's byte order never decides it.
	e := newEnv(t)
	e.seed(t, "C0001", "ZZZ")
	e.seed(t, "C0002", "1ST")
	e.seed(t, "C0003", "ABC")
	e.seed(t, "C0004", "abc")
	got, err := e.repo.ListFrom(context.Background(), "", 300)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(names(got)) != fmt.Sprint([]string{"C0004|abc   ", "C0003|ABC   ", "C0001|ZZZ   ", "C0002|1ST   "}) {
		t.Fatalf("got %q", names(got))
	}
}

func TestListFrom_Errors(t *testing.T) {
	cases := []struct {
		name string
		err  error
		pos  string
		kind domainerr.Kind
	}{
		{"lock timeout", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913}, "", domainerr.Unavailable},
		{"connection lost", db2fake.DBError{SQLSTATE: "08S01", SQLCODE: -30080}, "", domainerr.Unavailable},
		{"not authorized", db2fake.DBError{SQLSTATE: "42501", SQLCODE: -551}, "", domainerr.Internal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.fake.FailQuery("NWLIB.CUSMST", c.err)
			_, err := e.repo.ListFrom(context.Background(), c.pos, 300)
			if k, _ := domainerr.KindOf(err); k != c.kind {
				t.Fatalf("kind %v, err %v", k, err)
			}
			if perr := e.repo.Ping(context.Background()); perr == nil {
				t.Fatal("ping must fail too")
			}
		})
	}
}

func TestListFrom_CharacterTheCCSIDCannotHoldIsInvalidArgument(t *testing.T) {
	e := newEnv(t)
	_, err := e.repo.ListFrom(context.Background(), "€UR", 300)
	if k, _ := domainerr.KindOf(err); k != domainerr.InvalidArgument {
		t.Fatalf("got %v", err)
	}
}

func TestListFrom_PositionLongerThanW1POS(t *testing.T) {
	e := newEnv(t)
	_, err := e.repo.ListFrom(context.Background(), "123456789012345678901", 300)
	if k, _ := domainerr.KindOf(err); k != domainerr.InvalidArgument {
		t.Fatalf("got %v", err)
	}
}

func TestListFrom_StoreNotConnected(t *testing.T) {
	e := newEnv(t)
	_ = e.store.Close(context.Background())
	_, err := e.repo.ListFrom(context.Background(), "", 300)
	if k, _ := domainerr.KindOf(err); k != domainerr.Unavailable {
		t.Fatalf("got %v", err)
	}
}

func TestListFrom_TimeoutIsADeadlineError(t *testing.T) {
	e := newEnv(t)
	e.seed(t, "T0001", "Slow")
	e.fake.SetLatency(2 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := e.repo.ListFrom(ctx, "", 300)
	if err == nil {
		t.Fatal("want a deadline error")
	}
	if code, _ := svcruntime.Classify(err); code.String() != "DeadlineExceeded" {
		t.Fatalf("code %v err %v", code, err)
	}
}

func TestPing_OK(t *testing.T) {
	e := newEnv(t)
	if err := e.repo.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
}
