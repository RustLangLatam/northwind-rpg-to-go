package repositories_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	"milton_prism/core/services/nw100r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
)

var modes = []string{"*NONE", "*CS"}

func cust(id, name string) domain.Customer {
	return domain.Customer{Cust: id, Name: name, City: "Berlin", Cnty: "Germany"}
}

func names(cs []domain.Customer) string {
	var n []string
	for _, c := range cs {
		n = append(n, c.Name)
	}
	return strings.Join(n, "|")
}

func TestListFrom_KeyedRangeInEbcdicOrder(t *testing.T) {
	for _, mode := range modes {
		f := newFixture(t, mode)
		// out of order, with a deleted row, equal names and a name that Go and EBCDIC order differently
		f.seed(t, cust("C0005", "ABC"))
		f.seed(t, cust("C0001", "abc"))
		f.seed(t, cust("C0002", "Zeta"))
		dead := cust("C0003", "Beta")
		dead.Stat = "D"
		f.seed(t, dead)
		f.seed(t, cust("C0004", "Same"))
		f.seed(t, cust("C0006", "Same"))
		f.seed(t, cust("C0007", "1ST"))
		got, err := f.repo.ListFrom(context.Background(), "", 500)
		if err != nil {
			t.Fatal(err)
		}
		// EBCDIC: lower case before upper case, letters before digits; equal names in arrival order.
		if want := "abc|ABC|Same|Same|Zeta|1ST"; names(got) != want {
			t.Fatalf("%s: got %s want %s", mode, names(got), want)
		}
		if got[2].Cust != "C0004" || got[3].Cust != "C0006" {
			t.Fatalf("equal names left arrival order: %s %s", got[2].Cust, got[3].Cust)
		}
		got, err = f.repo.ListFrom(context.Background(), "Same", 500)
		if err != nil || names(got) != "Same|Same|Zeta|1ST" {
			t.Fatalf("%s: from Same: %v %s", mode, err, names(got))
		}
		got, err = f.repo.ListFrom(context.Background(), "", 3)
		if err != nil || len(got) != 3 {
			t.Fatalf("limit: %v %d", err, len(got))
		}
	}
}

func TestListFrom_Failure(t *testing.T) {
	f := newFixture(t, "*NONE")
	f.fake.FailQuery(f.table.Qualified(), db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	_, err := f.repo.ListFrom(context.Background(), "", 10)
	if !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("a lost connection is Unavailable: %v", err)
	}
	f.fake.FailQuery(f.table.Qualified(), db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, err := f.repo.ListFrom(context.Background(), "", 10); !domainerr.Is(err, domainerr.Aborted) {
		t.Fatalf("a lock timeout is Aborted: %v", err)
	}
	f.fake.FailQuery(f.table.Qualified(), db2fake.DBError{SQLSTATE: "42704", SQLCODE: -204})
	_, err = f.repo.ListFrom(context.Background(), "", 10)
	var de *db2access.Error
	if err == nil || !errors.As(err, &de) {
		t.Fatalf("another failure keeps its db2access.Error: %v", err)
	}
}

func TestGet_FoundNotFoundAndError(t *testing.T) {
	for _, mode := range modes {
		f := newFixture(t, mode)
		f.seed(t, cust("C0001", "One"))
		deleted := cust("C0002", "Two")
		deleted.Stat = "D"
		deleted.CrDt = date(t, "31299").CrDt
		f.seed(t, deleted)
		f.seed(t, cust("C0003", "Three"))
		c, ok, err := f.repo.Get(context.Background(), "C0002")
		if err != nil || !ok || c.Name != "Two" || c.Stat != "D" || c.CrDt.Plain() != "031299" && c.CrDt.Plain() != "31299" {
			t.Fatalf("%s: a deleted customer is still chained: %+v %v %v", mode, c, ok, err)
		}
		if _, ok, err := f.repo.Get(context.Background(), "C0009"); err != nil || ok {
			t.Fatalf("not found: %v %v", ok, err)
		}
		f.fake.FailQuery(f.table.Qualified(), db2fake.DBError{SQLSTATE: "08003", SQLCODE: -30080})
		if _, _, err := f.repo.Get(context.Background(), "C0001"); !domainerr.Is(err, domainerr.Unavailable) {
			t.Fatalf("error path: %v", err)
		}
	}
}

func TestInsert_WritesEveryColumnAndRefusesDuplicates(t *testing.T) {
	for _, mode := range modes {
		f := newFixture(t, mode)
		c := date(t, "31224")
		c.Cust, c.Name, c.Cont, c.Titl, c.Addr = "C0001", "Müller & Söhne", "Hans", "Owner", "Hauptstr. 1"
		c.City, c.Regn, c.Post, c.Cnty, c.Phon, c.Fax, c.ChUs = "München", "BY", "80331", "Germany", "089-123", "089-124", "TESTUSER"
		if err := f.repo.Insert(context.Background(), c); err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		got, ok, err := f.repo.Get(context.Background(), "C0001")
		if err != nil || !ok || !got.Same(c) {
			t.Fatalf("%s: read back %+v %v %v", mode, got, ok, err)
		}
		err = f.repo.Insert(context.Background(), c)
		if !domainerr.Is(err, domainerr.AlreadyExists) {
			t.Fatalf("%s: duplicate key is AlreadyExists: %v", mode, err)
		}
	}
}

func TestInsert_RefusesACharacterTheCcsidCannotHold(t *testing.T) {
	f := newFixture(t, "*CS")
	c := cust("C0001", "Euro € Ltd")
	err := f.repo.Insert(context.Background(), c)
	if !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("the euro sign is not in CCSID 273: %v", err)
	}
	if _, ok, _ := f.repo.Get(context.Background(), "C0001"); ok {
		t.Fatal("nothing is written")
	}
	code, _ := svcruntime.Classify(err)
	if code != codes.InvalidArgument {
		t.Fatalf("code %v", code)
	}
}

func TestInsert_FailureOnExec(t *testing.T) {
	f := newFixture(t, "*NONE")
	f.fake.FailExec(db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if err := f.repo.Insert(context.Background(), cust("C0001", "A")); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("%v", err)
	}
}

func TestInsert_UnjournaledTableIsRefusedAtWrite(t *testing.T) {
	f := newFixture(t, "*CS")
	f.fake.Journal(f.table.Qualified(), false)
	err := f.repo.Insert(context.Background(), cust("C0001", "A"))
	var de *db2access.Error
	if !errors.As(err, &de) || !de.Journal() {
		t.Fatalf("a write to an unjournaled table is SQL7008: %v", err)
	}
}

func TestUpdateIfUnchanged_WritesOnlyWhenTheRecordIsAsRead(t *testing.T) {
	for _, mode := range modes {
		f := newFixture(t, mode)
		base := cust("C0001", "One")
		base.CrDt, base.ChDt = date(t, "10199").CrDt, date(t, "10199").ChDt
		f.seed(t, base)
		f.seed(t, cust("C0002", "Other"))
		next := base
		next.Name, next.Stat = "Uno", "D"
		next.ChDt = date(t, "20200").ChDt
		ok, err := f.repo.UpdateIfUnchanged(context.Background(), base, next)
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", mode, ok, err)
		}
		got, _, _ := f.repo.Get(context.Background(), "C0001")
		if !got.Same(next) {
			t.Fatalf("%s: stored %+v", mode, got)
		}
		other, _, _ := f.repo.Get(context.Background(), "C0002")
		if other.Name != "Other" {
			t.Fatal("another key was written")
		}
		// a second writer still holds the old image: the record changed under it
		again := base
		again.Name = "Eins"
		ok, err = f.repo.UpdateIfUnchanged(context.Background(), base, again)
		if err != nil || ok {
			t.Fatalf("%s: a changed record matches no row: %v %v", mode, ok, err)
		}
		got, _, _ = f.repo.Get(context.Background(), "C0001")
		if got.Name != "Uno" {
			t.Fatalf("%s: nothing is written on a conflict: %+v", mode, got)
		}
		gone := cust("C0009", "Gone")
		if ok, err := f.repo.UpdateIfUnchanged(context.Background(), gone, gone); err != nil || ok {
			t.Fatalf("a missing record matches no row: %v %v", ok, err)
		}
	}
}

func TestUpdateIfUnchanged_Failure(t *testing.T) {
	f := newFixture(t, "*CS")
	f.seed(t, cust("C0001", "One"))
	f.fake.FailExec(db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	c := cust("C0001", "One")
	next := c
	next.Name = "Uno"
	if _, err := f.repo.UpdateIfUnchanged(context.Background(), c, next); !domainerr.Is(err, domainerr.Aborted) {
		t.Fatalf("%v", err)
	}
	f.fake.FailExec(nil)
	bad := next
	bad.Name = "Bad €"
	if _, err := f.repo.UpdateIfUnchanged(context.Background(), c, bad); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("%v", err)
	}
}

func TestPing_OkAndFailure(t *testing.T) {
	f := newFixture(t, "*NONE")
	if err := f.repo.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.fake.FailQuery(f.table.Qualified(), db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if err := f.repo.Ping(context.Background()); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("%v", err)
	}
}

func TestListFrom_TimeoutPath(t *testing.T) {
	f := newFixture(t, "*NONE")
	f.seed(t, cust("C0001", "One"))
	f.fake.SetLatency(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := f.repo.ListFrom(ctx, "", 10)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a deadline is DeadlineExceeded: %v", err)
	}
	if code, _ := svcruntime.Classify(err); code != codes.DeadlineExceeded {
		t.Fatalf("code %v", code)
	}
}

func TestNotConnectedStoreIsUnavailable(t *testing.T) {
	f := newFixture(t, "*NONE")
	if err := f.hold.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, _, err := f.repo.Get(context.Background(), "C0001")
	if code, _ := svcruntime.Classify(err); code != codes.Unavailable {
		t.Fatalf("%v", err)
	}
}
