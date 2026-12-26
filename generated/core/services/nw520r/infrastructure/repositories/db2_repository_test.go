package repositories_test

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"milton_prism/core/services/nw520r/domain"
	"milton_prism/core/services/nw520r/infrastructure/repositories"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
)

type rig struct {
	fake   *db2fake.Fake
	repo   *repositories.Db2
	tables repositories.Tables
	holder *svcruntime.Holder[*db2access.Store]
}

func setEnv(t *testing.T, mode string) {
	t.Helper()
	for k, v := range map[string]string{
		"DB2_HOST": "ibmi.example", "DB2_LIBRARY": "NWLIB", "DB2_USER": "NWUSER",
		"DB2_PASSWORD": "pw-for-tests", "DB2_COMMIT_MODE": mode, "DB2_CCSID": "37",
	} {
		t.Setenv(k, v)
	}
}

func newRig(t *testing.T, mode string) *rig {
	t.Helper()
	setEnv(t, mode)
	cfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := repositories.NewTables("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.ShuffleUnordered(7)
	fake.Declare(tables.Codtbl, tables.Cusdem, tables.Cusmst)
	fake.Journal(tables.Cusdem.Qualified(), true)
	holder := &svcruntime.Holder[*db2access.Store]{}
	holder.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, tables.Written()...)
	}, 10*time.Millisecond)
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	deadline := time.Now().Add(5 * time.Second)
	for holder.Ready(context.Background()) != nil {
		if time.Now().After(deadline) {
			t.Fatal("the store never connected")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return &rig{fake: fake, repo: repositories.NewDb2(holder, tables, cfg.CommitMode), tables: tables, holder: holder}
}

func (r *rig) seed(t *testing.T, tb db2access.Table, kv ...string) {
	t.Helper()
	var set []db2access.Assign
	for i := 0; i < len(kv); i += 2 {
		set = append(set, db2access.Assign{Column: kv[i], Value: kv[i+1]})
	}
	st, err := tb.Insert(set)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.fake.Seed(st); err != nil {
		t.Fatal(err)
	}
}

func kind(err error) domainerr.Kind { k, _ := domainerr.KindOf(err); return k }

var modes = []string{"*NONE", "*CS"}

func TestName_FoundAndNot(t *testing.T) {
	for _, m := range modes {
		r := newRig(t, m)
		r.seed(t, r.tables.Cusmst, "CMCUST", "C0002", "CMNAME", "OTHER")
		r.seed(t, r.tables.Cusmst, "CMCUST", "C0001", "CMNAME", "ACME CORP")
		name, ok, err := r.repo.Name(context.Background(), "C0001")
		if err != nil || !ok || strings.TrimRight(name, " ") != "ACME CORP" {
			t.Fatalf("%s: %q %v %v", m, name, ok, err)
		}
		if _, ok, err := r.repo.Name(context.Background(), "C9999"); ok || err != nil {
			t.Fatalf("%s: %v %v", m, ok, err)
		}
	}
}

func TestDescription_KeyedByTypeAndCode(t *testing.T) {
	r := newRig(t, "*NONE")
	r.seed(t, r.tables.Codtbl, "CTTYPE", "REG", "CTCODE", "GOLD", "CTDESC", "A region")
	r.seed(t, r.tables.Codtbl, "CTTYPE", "DEM", "CTCODE", "SILVER", "CTDESC", "Silver")
	r.seed(t, r.tables.Codtbl, "CTTYPE", "DEM", "CTCODE", "GOLD", "CTDESC", "Gold customer")
	d, ok, err := r.repo.Description(context.Background(), "DEM", "GOLD")
	if err != nil || !ok || strings.TrimRight(d, " ") != "Gold customer" {
		t.Fatalf("%q %v %v", d, ok, err)
	}
	if _, ok, _ := r.repo.Description(context.Background(), "DEM", "NOPE"); ok {
		t.Fatal("found a code that is not there")
	}
	if _, ok, _ := r.repo.Description(context.Background(), "TER", "GOLD"); ok {
		t.Fatal("found a code of another table")
	}
}

// Keys that Go and EBCDIC order differently: lower case before upper case, letters
// before digits. Db2 for i orders in *HEX; the repository must not re-sort in Go.
func TestList_EBCDICOrderOtherCustomersAndLimit(t *testing.T) {
	r := newRig(t, "*NONE")
	for _, c := range [][2]string{{"C0001", "1ST"}, {"C0002", "NOTMINE"}, {"C0001", "ZZZ"}, {"C0001", "ABC"}, {"C0001", "abc"}, {"C0003", "abc"}} {
		r.seed(t, r.tables.Cusdem, "CDCUST", c[0], "CDTYPE", c[1])
	}
	got, err := r.repo.List(context.Background(), "C0001", 100)
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		got[i] = strings.TrimRight(got[i], " ")
	}
	if want := []string{"abc", "ABC", "ZZZ", "1ST"}; !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	got, err = r.repo.List(context.Background(), "C0001", 2)
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if got, _ := r.repo.List(context.Background(), "C7777", 100); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestExistsAddRemove(t *testing.T) {
	for _, m := range modes {
		r := newRig(t, m)
		ctx := context.Background()
		r.seed(t, r.tables.Cusdem, "CDCUST", "C0002", "CDTYPE", "GOLD")
		if ok, err := r.repo.Exists(ctx, "C0001", "GOLD"); ok || err != nil {
			t.Fatalf("%s: %v %v", m, ok, err)
		}
		if err := r.repo.Add(ctx, "C0001", "GOLD"); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
		if ok, err := r.repo.Exists(ctx, "C0001", "GOLD"); !ok || err != nil {
			t.Fatalf("%s: %v %v", m, ok, err)
		}
		// The unique key (CDCUST, CDTYPE) refuses a second record.
		if err := r.repo.Add(ctx, "C0001", "GOLD"); kind(err) != domainerr.AlreadyExists {
			t.Fatalf("%s: duplicate: %v", m, err)
		}
		if ok, err := r.repo.Remove(ctx, "C0001", "GOLD"); !ok || err != nil {
			t.Fatalf("%s: %v %v", m, ok, err)
		}
		if ok, err := r.repo.Remove(ctx, "C0001", "GOLD"); ok || err != nil {
			t.Fatalf("%s: second remove: %v %v", m, ok, err)
		}
		// Only the customer's own record went.
		if ok, _ := r.repo.Exists(ctx, "C0002", "GOLD"); !ok {
			t.Fatalf("%s: another customer's record was removed", m)
		}
	}
}

func TestWritesGoThroughATransactionUnderCommitmentControl(t *testing.T) {
	r := newRig(t, "*CS")
	if err := r.repo.Add(context.Background(), "C0001", "GOLD"); err != nil {
		t.Fatal(err)
	}
	if r.fake.Commits() != 1 {
		t.Fatalf("commits %d", r.fake.Commits())
	}
	r = newRig(t, "*NONE")
	if err := r.repo.Add(context.Background(), "C0001", "GOLD"); err != nil {
		t.Fatal(err)
	}
	if r.fake.Commits() != 0 {
		t.Fatalf("commits %d under *NONE", r.fake.Commits())
	}
}

func TestAddRefusesACharacterTheCCSIDCannotHold(t *testing.T) {
	r := newRig(t, "*NONE")
	err := r.repo.Add(context.Background(), "C0001", "€")
	if kind(err) != domainerr.InvalidArgument {
		t.Fatalf("%v", err)
	}
	if ok, _ := r.repo.Exists(context.Background(), "C0001", "?"); ok {
		t.Fatal("a substitution character was stored")
	}
}

func TestDatabaseFailuresAreUnavailable(t *testing.T) {
	r := newRig(t, "*NONE")
	ctx := context.Background()
	lock := db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913}
	for name, call := range map[string]func() error{
		"Name":        func() error { _, _, err := r.repo.Name(ctx, "C0001"); return err },
		"Description": func() error { _, _, err := r.repo.Description(ctx, "DEM", "GOLD"); return err },
		"List":        func() error { _, err := r.repo.List(ctx, "C0001", 10); return err },
		"Exists":      func() error { _, err := r.repo.Exists(ctx, "C0001", "GOLD"); return err },
		"Ping":        func() error { return r.repo.Ping(ctx) },
	} {
		for _, tb := range []db2access.Table{r.tables.Cusmst, r.tables.Codtbl, r.tables.Cusdem} {
			r.fake.FailQuery(tb.Qualified(), lock)
		}
		err := call()
		var dbErr *db2access.Error
		if kind(err) != domainerr.Unavailable || !errors.As(err, &dbErr) || dbErr.SQLCode != -913 {
			t.Errorf("%s: %v", name, err)
		}
		for _, tb := range []db2access.Table{r.tables.Cusmst, r.tables.Codtbl, r.tables.Cusdem} {
			r.fake.FailQuery(tb.Qualified(), nil)
		}
	}
	r.fake.FailExec(db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if err := r.repo.Add(ctx, "C0001", "GOLD"); kind(err) != domainerr.Unavailable {
		t.Errorf("Add: %v", err)
	}
	if _, err := r.repo.Remove(ctx, "C0001", "GOLD"); kind(err) != domainerr.Unavailable {
		t.Errorf("Remove: %v", err)
	}
}

func TestStoreNotConnectedIsUnavailable(t *testing.T) {
	setEnv(t, "*NONE")
	tables, err := repositories.NewTables("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewDb2(&svcruntime.Holder[*db2access.Store]{}, tables, db2access.CommitNone)
	ctx := context.Background()
	if _, _, err := repo.Name(ctx, "C0001"); kind(err) != domainerr.Unavailable || !errors.Is(err, svcruntime.ErrNotReady) {
		t.Errorf("%v", err)
	}
	if err := repo.Add(ctx, "C0001", "GOLD"); kind(err) != domainerr.Unavailable {
		t.Errorf("%v", err)
	}
	if err := repo.Ping(ctx); !errors.Is(err, svcruntime.ErrNotReady) {
		t.Errorf("%v", err)
	}
}

func TestAQueryPastItsDeadlineFails(t *testing.T) {
	r := newRig(t, "*NONE")
	r.fake.SetLatency(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, _, err := r.repo.Name(ctx, "C0001")
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%v", err)
	}
}

func TestTablesDeclareTheFacts(t *testing.T) {
	tb, err := repositories.NewTables("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	if len(tb.Cusmst.Columns()) != 15 || len(tb.Codtbl.Columns()) != 5 || len(tb.Cusdem.Columns()) != 2 {
		t.Fatal("column counts differ from the schema facts")
	}
	if got := tb.Cusdem.UniqueKeys(); len(got) != 1 || !slices.Equal(got[0], []string{"CDCUST", "CDTYPE"}) {
		t.Fatalf("%v", got)
	}
	if len(tb.Written()) != 1 || tb.Written()[0].Name() != "CUSDEM" {
		t.Fatal("only CUSDEM is written")
	}
	_ = domain.CodeLen
}
