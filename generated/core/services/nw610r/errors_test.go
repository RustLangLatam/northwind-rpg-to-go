package nw610r_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/core/services/nw610r/infrastructure/repositories"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw610r/v1"
)

var (
	hostDown   = db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080}
	lockTimout = db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913}
	badSyntax  = db2fake.DBError{SQLSTATE: "42704", SQLCODE: -204}
)

func TestEveryStoreReadFailsAsUnavailable(t *testing.T) {
	e := newEnv(t, opts{})
	e.fake.FailQuery("NWLIB.ORDHDR", hostDown)
	_, err := e.screen.Fmt01(e.ctx(), &pb.Nw610RFmt01Request{})
	if code(err) != codes.Unavailable {
		t.Fatalf("ORDHDR on start: %v", err)
	}
	e.fake.FailQuery("NWLIB.ORDHDR", nil)

	sc := e.start("").GetShown().GetSflctl()
	e.fake.FailQuery("NWLIB.CUSMST", hostDown)
	if _, err = e.page(sc.GetPageToken(), sc.GetScreenState(), nil, 0); code(err) != codes.Unavailable {
		t.Fatalf("CUSMST on a page: %v", err)
	}
	e.fake.FailQuery("NWLIB.CUSMST", nil)

	e.fake.FailQuery("NWLIB.ORDHDR", hostDown)
	if _, err = e.page(sc.GetPageToken(), sc.GetScreenState(), nil, 0); code(err) != codes.Unavailable {
		t.Fatalf("ORDHDR on a page: %v", err)
	}
	if _, err = e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{C1Cust: "C0001", ScreenState: sc.GetScreenState()}); code(err) != codes.Unavailable {
		t.Fatalf("ORDHDR on a reload: %v", err)
	}
	e.fake.FailQuery("NWLIB.ORDHDR", nil)

	e.fake.FailQuery("NWLIB.ORDDTL", hostDown)
	if _, err = e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "5"}), 0); code(err) != codes.Unavailable {
		t.Fatalf("ORDDTL on option 5: %v", err)
	}
	e.fake.FailQuery("NWLIB.ORDDTL", nil)

	e.fake.FailQuery("NWLIB.PRDMST", hostDown)
	if _, err = e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "5"}), 0); code(err) != codes.Unavailable {
		t.Fatalf("PRDMST on option 5: %v", err)
	}
	e.fake.FailQuery("NWLIB.PRDMST", nil)

	// a lock timeout asks the caller to retry; an unknown SQL error is internal
	e.fake.FailQuery("NWLIB.ORDHDR", lockTimout)
	if _, err = e.page(sc.GetPageToken(), sc.GetScreenState(), nil, 0); code(err) != codes.Aborted {
		t.Fatalf("lock timeout: %v", err)
	}
	e.fake.FailQuery("NWLIB.ORDHDR", badSyntax)
	if _, err = e.page(sc.GetPageToken(), sc.GetScreenState(), nil, 0); code(err) != codes.Internal {
		t.Fatalf("SQL error: %v", err)
	}
}

func TestCancelWriteFailureAndPrintFailureAreHandledAsTheSourceDoes(t *testing.T) {
	for _, mode := range []string{"*NONE", "*CS"} {
		e := newEnv(t, opts{mode: mode})
		sc := e.start("").GetShown().GetSflctl()
		e.fake.FailExec(lockTimout)
		_, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "4"}), 0)
		if code(err) != codes.Aborted {
			t.Fatalf("%s: write failure: %v", mode, err)
		}
		e.fake.FailExec(nil)
		if e.status("1001") != "O" {
			t.Fatalf("%s: nothing may be written after a failed UPDATE", mode)
		}
		// printing: every table of NW620R failing is swallowed by the CL's MONMSG
		for _, tbl := range []string{"ORDDTL", "PRDMST"} {
			e.fake.FailQuery("NWLIB."+tbl, hostDown)
			pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "6"}), 0)
			e.fake.FailQuery("NWLIB."+tbl, nil)
			if err != nil || pg.GetMessage() != "PRINTED" || len(pg.GetSpooled()) != 0 {
				t.Fatalf("%s %s: %v %v", mode, tbl, pg.GetMessage(), err)
			}
		}
		// the customer table failing breaks the page the program shows afterwards, not the print
		e.fake.FailQuery("NWLIB.CUSMST", hostDown)
		_, err = e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "6"}), 0)
		e.fake.FailQuery("NWLIB.CUSMST", nil)
		if code(err) != codes.Unavailable {
			t.Fatalf("%s: CUSMST: %v", mode, err)
		}
		if files, _ := filepath.Glob(filepath.Join(e.out, "*.prt")); len(files) != 0 {
			t.Fatalf("%s: nothing may be spooled while the files fail: %v", mode, files)
		}
	}
}

func TestCancelIsOptimisticWhenAnotherJobChangesTheOrder(t *testing.T) {
	for _, mode := range []string{"*NONE", "*CS"} {
		e := newEnv(t, opts{mode: mode})
		e.repo.SetBeforeUpdateHook(func() {
			// another job ships the order after the read and before the UPDATE
			st, err := e.tables.Ordhdr.Update([]db2access.Assign{{Column: "OHSTAT", Value: "S"}},
				[]db2access.Cond{{Column: "OHORD#", Op: db2access.Eq, Value: "1001"}})
			if err != nil {
				t.Error(err)
				return
			}
			if err := e.run(st, mode); err != nil {
				t.Error(err)
			}
		})
		_, err := e.repo.CancelOrder(context.Background(), mustOrd(t, "1001"))
		if !domainerr.Is(err, domainerr.Aborted) {
			t.Fatalf("%s: want Aborted, got %v", mode, err)
		}
		if got := e.status("1001"); got != "S" {
			t.Fatalf("%s: the other job's status must stand, got %q", mode, got)
		}
	}
}

func TestCancelOrderOutcomes(t *testing.T) {
	for _, mode := range []string{"*NONE", "*CS"} {
		e := newEnv(t, opts{mode: mode})
		for ord, want := range map[string]domain.CancelResult{"1001": domain.CancelDone, "1002": domain.CancelShipped, "9999999": domain.CancelNotFound} {
			got, err := e.repo.CancelOrder(context.Background(), mustOrd(t, ord))
			if err != nil || got != want {
				t.Fatalf("%s order %s: %v %v", mode, ord, got, err)
			}
		}
		if e.status("1001") != "C" || e.status("1002") != "S" || e.status("1003") != "O" {
			t.Fatalf("%s: statuses", mode)
		}
	}
}

func TestTimeoutAndNotReadyAndCharacterGuard(t *testing.T) {
	e := newEnv(t, opts{})
	e.fake.SetLatency(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := e.repo.ListOrders(ctx, "", true, 10)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline: %v", err)
	}
	e.fake.SetLatency(0)

	if _, err = e.repo.ListOrders(context.Background(), "€", false, 10); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("euro sign: %v", err)
	}
	if _, _, err = e.repo.CustomerName(context.Background(), "A€"); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("euro sign in a key: %v", err)
	}

	cold := newEnv(t, opts{noStore: true})
	if err := cold.repo.Ping(context.Background()); !domainerr.Is(err, domainerr.Unavailable) && err == nil {
		t.Fatalf("ping without a store: %v", err)
	}
	if _, _, err := cold.repo.GetOrder(context.Background(), mustOrd(t, "1")); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("GetOrder without a store: %v", err)
	}
}

func TestRepositoryReadsKeyedAndRangeRowsOfSeveralKeys(t *testing.T) {
	e := newEnv(t, opts{})
	ctx := context.Background()
	h, found, err := e.repo.GetOrder(ctx, mustOrd(t, "1001"))
	if err != nil || !found || h.Customer != "C0001" || h.Freight.Plain() != "12.50" || h.Total.Plain() != "100.00" {
		t.Fatalf("GetOrder: %+v %v %v", h, found, err)
	}
	if _, found, _ = e.repo.GetOrder(ctx, mustOrd(t, "4242")); found {
		t.Fatal("order 4242 does not exist")
	}
	lines, err := e.repo.OrderLines(ctx, mustOrd(t, "1001"))
	if err != nil || len(lines) != 2 || lines[0].Line.Plain() != "1" || lines[1].Line.Plain() != "2" {
		t.Fatalf("OrderLines (inserted 2 before 1, other orders around): %v %v", lines, err)
	}
	if lines, _ = e.repo.OrderLines(ctx, mustOrd(t, "4242")); len(lines) != 0 {
		t.Fatalf("lines of a missing order: %v", lines)
	}
	n, found, err := e.repo.CustomerName(ctx, "C0002")
	if err != nil || !found || n[:7] != "Ana Tru" {
		t.Fatalf("CustomerName: %q %v %v", n, found, err)
	}
	if _, found, _ = e.repo.CustomerName(ctx, "C0003"); found {
		t.Fatal("C0003 has no customer row")
	}
	if p, found, _ := e.repo.ProductName(ctx, mustOrd(t, "12")); !found || p[:5] != "Chang" {
		t.Fatalf("ProductName: %q %v", p, found)
	}
	if _, found, _ = e.repo.ProductName(ctx, mustOrd(t, "11")); found {
		t.Fatal("product 11 is not in PRDMST")
	}
	co, err := e.repo.CompanyName(ctx)
	if err != nil || co[:15] != "ACME TRADING CO" {
		t.Fatalf("CompanyName: %q %v", co, err)
	}
	all, err := e.repo.ListOrders(ctx, "", true, 999)
	if err != nil || len(all) != 18 || all[0].Order.Plain() != "1001" || all[17].Order.Plain() != "2014" {
		t.Fatalf("all orders: %d %v", len(all), err)
	}
	one, err := e.repo.ListOrders(ctx, "C0001", false, 999)
	if err != nil || len(one) != 2 || one[0].Order.Plain() != "1003" || one[1].Order.Plain() != "1001" {
		t.Fatalf("C0001 orders newest first: %v %v", one, err)
	}
	capped, err := e.repo.ListOrders(ctx, "", true, 5)
	if err != nil || len(capped) != 5 {
		t.Fatalf("limit: %d %v", len(capped), err)
	}
}

func TestMapErrorKinds(t *testing.T) {
	cases := map[string]struct {
		err  error
		kind domainerr.Kind
	}{
		"too many rows":  {db2access.ErrTooManyRows, domainerr.ResourceExhausted},
		"result too big": {db2access.ErrResultTooLarge, domainerr.ResourceExhausted},
		"limit":          {db2access.ErrLimitTooLarge, domainerr.ResourceExhausted},
		"charset":        {&db2access.Error{SQLState: db2access.SQLStateNotRepresentable}, domainerr.InvalidArgument},
		"connection":     {&db2access.Error{SQLState: "08004"}, domainerr.Unavailable},
	}
	for name, c := range cases {
		if k, _ := domainerr.KindOf(repositories.MapError(c.err)); k != c.kind {
			t.Errorf("%s: kind %v, want %v", name, k, c.kind)
		}
	}
	if repositories.MapError(nil) != nil {
		t.Error("nil stays nil")
	}
}
