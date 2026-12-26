package repositories_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"milton_prism/core/services/nw700r/infrastructure/repositories"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
)

const schema = "NWLIB"

type rig struct {
	fake   *db2fake.Fake
	table  db2access.Table
	holder *svcruntime.Holder[*db2access.Store]
	repo   *repositories.CustomerRepository
	cfg    db2access.Config
}

func setEnv(t *testing.T, extra map[string]string) {
	t.Helper()
	for k, v := range map[string]string{
		"DB2_HOST": "ibmi.example", "DB2_LIBRARY": schema, "DB2_USER": "NWUSER",
		"DB2_PASSWORD": "pw-for-tests", "DB2_COMMIT_MODE": "*NONE", "DB2_CCSID": "37",
	} {
		t.Setenv(k, v)
	}
	for k, v := range extra {
		t.Setenv(k, v)
	}
}

func newRig(t *testing.T, started bool, extra map[string]string) *rig {
	t.Helper()
	setEnv(t, extra)
	cfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	table, err := repositories.CusmstTable(cfg.Library)
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.ShuffleUnordered(7)
	h := &svcruntime.Holder[*db2access.Store]{}
	if started {
		h.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
			return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg)
		}, 10*time.Millisecond)
		t.Cleanup(func() { _ = h.Close(context.Background()) })
		deadline := time.After(5 * time.Second)
		for h.Ready(context.Background()) != nil {
			select {
			case <-deadline:
				t.Fatal("store did not connect")
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	return &rig{fake: fake, table: table, holder: h, repo: repositories.NewCustomerRepository(h, table), cfg: cfg}
}

func (r *rig) seed(t *testing.T, number, name, city, country, status string) {
	t.Helper()
	ins, err := r.table.Insert([]db2access.Assign{
		{Column: "CMCUST", Value: number}, {Column: "CMNAME", Value: name}, {Column: "CMCITY", Value: city},
		{Column: "CMCNTY", Value: country}, {Column: "CMSTAT", Value: status},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.fake.Seed(ins); err != nil {
		t.Fatal(err)
	}
}

func kindOf(err error) domainerr.Kind { k, _ := domainerr.KindOf(err); return k }

func TestListReturnsCUSMSTL2KeyOrder(t *testing.T) {
	r := newRig(t, true, nil)
	// Out of order, with two countries, equal cities and equal countries.
	r.seed(t, "00030", "Third", "Zurich", "Swiss", "D")
	r.seed(t, "00010", "First", "Basel", "Swiss", " ")
	r.seed(t, "00040", "Fourth", "Austin", "USA", " ")
	r.seed(t, "00020", "Second", "Basel", "Swiss", " ")
	r.seed(t, "00050", "Fifth", "Austin", "Chile", " ")
	got, err := r.repo.ListByCountryCityCustomer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, c := range got {
		order = append(order, c.Number)
	}
	want := []string{"00050", "00010", "00020", "00030", "00040"}
	if len(order) != len(want) {
		t.Fatalf("order %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order %v, want %v", order, want)
		}
	}
	if got[3].Status != "D" || got[3].Name == "" || got[3].Country == "" {
		t.Fatalf("row %+v", got[3])
	}
}

// Db2 orders in EBCDIC: lower case before upper case, letters before digits.
func TestListOrdersCountriesInEBCDICSequence(t *testing.T) {
	r := newRig(t, true, nil)
	r.seed(t, "00001", "N", "C", "1ST", " ")
	r.seed(t, "00002", "N", "C", "ZZZ", " ")
	r.seed(t, "00003", "N", "C", "ABC", " ")
	r.seed(t, "00004", "N", "C", "abc", " ")
	got, err := r.repo.ListByCountryCityCustomer(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var order string
	for _, c := range got {
		order += c.Number[4:] + " "
	}
	if order != "4 3 2 1 " { // abc, ABC, ZZZ, 1ST
		t.Fatalf("order %q", order)
	}
}

func TestListEmptyFile(t *testing.T) {
	r := newRig(t, true, nil)
	got, err := r.repo.ListByCountryCityCustomer(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestListStoreNotConnectedIsUnavailable(t *testing.T) {
	r := newRig(t, false, nil)
	_, err := r.repo.ListByCountryCityCustomer(context.Background())
	if kindOf(err) != domainerr.Unavailable {
		t.Fatalf("err %v", err)
	}
	if r.repo.Ready(context.Background()) == nil {
		t.Fatal("ready before the store connected")
	}
}

func TestListLockTimeoutIsUnavailable(t *testing.T) {
	r := newRig(t, true, nil)
	r.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err := r.repo.ListByCountryCityCustomer(context.Background())
	var dbErr *db2access.Error
	if kindOf(err) != domainerr.Unavailable || !errors.As(err, &dbErr) || !dbErr.Retryable() {
		t.Fatalf("err %v", err)
	}
}

func TestListOtherDatabaseErrorIsInternal(t *testing.T) {
	r := newRig(t, true, nil)
	r.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "42501", SQLCODE: -551})
	_, err := r.repo.ListByCountryCityCustomer(context.Background())
	if err == nil || kindOf(err) != domainerr.Internal {
		t.Fatalf("err %v", err)
	}
}

func TestListRowCapIsResourceExhausted(t *testing.T) {
	r := newRig(t, true, map[string]string{"DB2_MAX_ROWS": "2"})
	for _, n := range []string{"00001", "00002", "00003"} {
		r.seed(t, n, "N", "C", "Chile", " ")
	}
	_, err := r.repo.ListByCountryCityCustomer(context.Background())
	if kindOf(err) != domainerr.ResourceExhausted || !errors.Is(err, db2access.ErrTooManyRows) {
		t.Fatalf("err %v", err)
	}
}

func TestListTimeoutIsDeadlineExceeded(t *testing.T) {
	r := newRig(t, true, nil)
	r.seed(t, "00001", "N", "C", "Chile", " ")
	r.fake.SetLatency(2 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := r.repo.ListByCountryCityCustomer(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
}

// Text the job CCSID cannot represent is refused by the platform guard (a PG sqlstate,
// not a host code), never stored.
func TestEuroSignIsRefusedByThePlatformGuard(t *testing.T) {
	r := newRig(t, true, nil)
	ins, err := r.table.Insert([]db2access.Assign{{Column: "CMCUST", Value: "00001"}, {Column: "CMNAME", Value: "Price \u20ac"}})
	if err == nil {
		err = r.fake.Seed(ins)
	}
	var dbErr *db2access.Error
	if !errors.As(err, &dbErr) || len(dbErr.SQLState) != 5 || dbErr.SQLState[:2] != "PG" {
		t.Fatalf("err %v", err)
	}
	if got, err := r.repo.ListByCountryCityCustomer(context.Background()); err != nil || len(got) != 0 {
		t.Fatalf("a refused row was stored: %v %v", got, err)
	}
}

func TestReadyPingsTheStore(t *testing.T) {
	r := newRig(t, true, nil)
	if err := r.repo.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if err := r.repo.Ready(context.Background()); err == nil {
		t.Fatal("ready although the read fails")
	}
}

func TestCollatorUsesEBCDICOrderAndBlankPadding(t *testing.T) {
	r := newRig(t, false, nil)
	c, err := repositories.NewCollator(r.table, 37)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		a, b string
		want int
	}{{"abc", "ABC", -1}, {"1ST", "ZZZ", 1}, {"Peru", "Peru   ", 0}, {"", "  ", 0}} {
		got, err := c.Compare(tc.a, tc.b)
		if err != nil || got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d", tc.a, tc.b, got, err, tc.want)
		}
	}
	if _, err := c.Compare("€", "x"); err == nil {
		t.Fatal("a character outside CCSID 37 was compared")
	}
}

func TestNewCollatorNeedsTheCountryColumn(t *testing.T) {
	col, _ := db2access.ParseColumn("OTHER", "CHAR(1)")
	tbl, _ := db2access.NewTable(schema, "OTHER", col)
	if _, err := repositories.NewCollator(tbl, 37); err == nil {
		t.Fatal("collator built without CMCNTY")
	}
}
