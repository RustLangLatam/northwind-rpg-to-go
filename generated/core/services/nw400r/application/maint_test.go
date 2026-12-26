package application_test

import (
	"strings"
	"testing"

	"milton_prism/core/services/nw400r/application"
	"milton_prism/core/services/nw400r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/screenstate"
)

func TestChangeShowsRecordAndNames(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	e.product(2, "Other", 0, 7, "1.00", 1)
	o := e.start()
	d := e.mustChoose(o, application.RowIn{Prd: 1, Opt: "2"})
	if d.Next != "DTLREC" || d.Detail == nil {
		t.Fatalf("%+v", d)
	}
	x := d.Detail
	if x.Mode != "CHANGE" || x.Prd != 1 || x.Name != "Chai" || x.Sup != 7 || x.Catg != 7 || x.Pric != "18.00" || x.Stck != 39 ||
		x.Supn != "Acme Foods" || x.Catn != "Beverages" || x.Qpu != "10 boxes" || x.Rolv != 5 || x.Disc != "N" {
		t.Fatalf("%+v", x)
	}
	if !x.Ind40 || x.Ind41 || x.Ind51 || x.Msg != "" {
		t.Fatalf("indicators %+v", x)
	}
}

func TestChangeAcceptedWritesRecordAndReturnsToList(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	d := e.mustChoose(e.start(), application.RowIn{Prd: 1, Opt: "2"})
	in := validDetail(d.State)
	in.Name = "Chai Tea" // lower case kept (CHECK(LC))
	in.Disc = "y"        // upper-cased by the display station
	r, err := e.app.Dtlrec(e.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Next != "SFLCTL" || r.List.Message != "Product changed" {
		t.Fatalf("%+v", r)
	}
	p, _ := e.get(1)
	if strings.TrimRight(p.Name, " ") != "Chai Tea" {
		t.Fatalf("name %q", p.Name)
	}
	if p.Prd != 1 || p.Sup != 7 || p.Catg != 7 || p.Pric.Plain() != "18.50" || p.Stck != 40 || p.Onor != 3 || p.Rolv != 10 || p.Disc != "Y" {
		t.Fatalf("%+v", p)
	}
	if got := e.page(r).Rows; len(got) != 1 || got[0].Name != "Chai Tea" || got[0].Pric != "18.50" {
		t.Fatalf("%+v", got)
	}
}

func TestChangeEditErrors(t *testing.T) {
	cases := []struct {
		name   string
		mod    func(*application.DetailIn)
		msg    string
		ind    int
		stored string
	}{
		{"name required", func(i *application.DetailIn) { i.Name = "   " }, "Product name is required", 51, ""},
		{"supplier not found", func(i *application.DetailIn) { i.Sup = 8 }, "Supplier not found", 52, ""},
		{"category not found", func(i *application.DetailIn) { i.Catg = 8 }, "Category not found", 53, ""},
		{"negative stock", func(i *application.DetailIn) { i.Stck = -1 }, "Stock cannot be negative", 54, ""},
		{"negative on order", func(i *application.DetailIn) { i.Onor = -1 }, "On order cannot be negative", 55, ""},
		{"stock wins over on order", func(i *application.DetailIn) { i.Stck, i.Onor = -2, -3 }, "Stock cannot be negative", 54, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.base()
			e.product(1, "Chai", 7, 7, "18.00", 39)
			d := e.mustChoose(e.start(), application.RowIn{Prd: 1, Opt: "2"})
			in := validDetail(d.State)
			c.mod(&in)
			r, err := e.app.Dtlrec(e.ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			if r.Next != "DTLREC" || r.Detail.Msg != c.msg || r.Detail.Message != c.msg {
				t.Fatalf("%+v", r.Detail)
			}
			got := map[int]bool{51: r.Detail.Ind51, 52: r.Detail.Ind52, 53: r.Detail.Ind53, 54: r.Detail.Ind54, 55: r.Detail.Ind55}
			for n, on := range got {
				if on != (n == c.ind) {
					t.Fatalf("indicator %d = %v", n, on)
				}
			}
			if p, _ := e.get(1); p.Stck != 39 { // nothing written
				t.Fatalf("written: %+v", p)
			}
			// the typed values stay on the screen, and fixing them lets the next Enter through
			fix := validDetail(r.State)
			r2, err := e.app.Dtlrec(e.ctx, fix)
			if err != nil || r2.Next != "SFLCTL" || r2.List.Message != "Product changed" {
				t.Fatalf("%+v %v", r2, err)
			}
		})
	}
}

func TestChangeRedisplayKeepsTypedValuesAndNames(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	d := e.mustChoose(e.start(), application.RowIn{Prd: 1, Opt: "2"})
	in := validDetail(d.State)
	in.Pric, in.Stck = "5.5", -1
	r, err := e.app.Dtlrec(e.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	x := r.Detail
	if x.Pric != "5.50" || x.Stck != -1 || x.Name != "Chai Tea" || x.Supn != "Acme Foods" || x.Catn != "Beverages" || x.Prd != 1 {
		t.Fatalf("%+v", x)
	}
}

func TestChangeCancelKeys(t *testing.T) {
	for _, k := range []application.Key{application.KeyCF12, application.KeyCF03} {
		e := newEnv(t)
		e.base()
		e.product(1, "Chai", 7, 7, "18.00", 39)
		d := e.mustChoose(e.start(), application.RowIn{Prd: 1, Opt: "2"})
		in := validDetail(d.State)
		in.Key = k
		r, err := e.app.Dtlrec(e.ctx, in)
		if err != nil || r.Next != "SFLCTL" || r.List.Message != "" { // F3 here only leaves CHGPRD
			t.Fatalf("%v %+v %v", k, r, err)
		}
		if p, _ := e.get(1); p.Stck != 39 {
			t.Fatalf("written: %+v", p)
		}
	}
}

func TestChangeOfMissingProductAndConcurrentChange(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	e.product(9, "Keep", 7, 7, "18.00", 39)
	o := e.start()
	// the record is deleted between the list and the option: CHAIN not found, MSG(1)
	cur, _ := e.get(1)
	if ok, err := e.repo.Delete(e.ctx, cur); err != nil || !ok {
		t.Fatal(ok, err)
	}
	r := e.mustChoose(o, application.RowIn{Prd: 1, Opt: "2"})
	if r.Next != "SFLCTL" || r.List.Message != "Product not found" {
		t.Fatalf("%+v", r)
	}
	// NEWPOS then LODPAG: when no record is left, MSG(6) replaces MSG(1)
	k, _ := e.get(9)
	if _, err := e.repo.Delete(e.ctx, k); err != nil {
		t.Fatal(err)
	}
	o = e.start()

	// a second session changes the record between the first session's screen and its Enter
	e.product(2, "Tofu", 7, 7, "10.00", 5)
	o = e.start()
	d := e.mustChoose(o, application.RowIn{Prd: 2, Opt: "2"})
	shown, _ := e.get(2)
	other := shown
	other.Stck = 99
	if ok, err := e.repo.Update(e.ctx, shown, other); err != nil || !ok {
		t.Fatal(ok, err)
	}
	c, err := e.app.Dtlrec(e.ctx, validDetail(d.State))
	if err != nil {
		t.Fatal(err)
	}
	if c.Next != "DTLREC" || c.Detail.Message != screenstate.ConflictMessage || c.Detail.Stck != 99 || c.Detail.Name != "Tofu" {
		t.Fatalf("%+v", c.Detail)
	}
	if p, _ := e.get(2); p.Stck != 99 || p.Name == "Chai Tea" { // nothing written by the first session
		t.Fatalf("%+v", p)
	}
	// the screen now shows the current record: Enter on it writes
	in := validDetail(c.State)
	r2, err := e.app.Dtlrec(e.ctx, in)
	if err != nil || r2.Next != "SFLCTL" || r2.List.Message != "Product changed" {
		t.Fatalf("%+v %v", r2, err)
	}
}

func TestDisplayIgnoresInputAndAnyKeyReturns(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	e.product(9, "Keep", 7, 7, "18.00", 39)
	d := e.mustChoose(e.start(), application.RowIn{Prd: 1, Opt: "5"})
	if d.Detail.Mode != "DISPLAY" || !d.Detail.Ind40 || !d.Detail.Ind41 {
		t.Fatalf("%+v", d.Detail)
	}
	in := validDetail(d.State)
	in.Key = application.KeyCF12
	r, err := e.app.Dtlrec(e.ctx, in)
	if err != nil || r.Next != "SFLCTL" || r.List.Message != "" {
		t.Fatalf("%+v %v", r, err)
	}
	if p, _ := e.get(1); p.Stck != 39 || p.Name == "" {
		t.Fatal("DISPLAY wrote")
	}
	// a missing product displays nothing and says nothing
	o := e.start()
	cur, _ := e.get(1)
	if _, err := e.repo.Delete(e.ctx, cur); err != nil {
		t.Fatal(err)
	}
	r2 := e.mustChoose(o, application.RowIn{Prd: 1, Opt: "5"})
	if r2.Next != "SFLCTL" || r2.List.Message != "" {
		t.Fatalf("%+v", r2)
	}
}

func TestDeleteConfirmCancelAndConflict(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	e.product(2, "Tofu", 7, 7, "10.00", 5)
	e.product(3, "Gum", 7, 7, "1.00", 5)
	o := e.start()
	d := e.mustChoose(o, application.RowIn{Prd: 1, Opt: "4"})
	if d.Next != "DLTREC" || d.Delete.Prd != 1 || d.Delete.Name != "Chai" || d.Delete.Conf != "N" {
		t.Fatalf("%+v", d)
	}
	// N: nothing deleted, the list returns with no message
	r, err := e.app.Dltrec(e.ctx, application.KeyEnter, "N", d.State)
	if err != nil || r.Next != "SFLCTL" || r.List.Message != "" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, found := e.get(1); !found {
		t.Fatal("deleted on N")
	}
	// F12: leaves too
	d = e.mustChoose(r, application.RowIn{Prd: 1, Opt: "4"})
	r, err = e.app.Dltrec(e.ctx, application.KeyCF12, "Y", d.State)
	if err != nil || r.Next != "SFLCTL" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, found := e.get(1); !found {
		t.Fatal("deleted on F12")
	}
	// Y deletes
	d = e.mustChoose(r, application.RowIn{Prd: 1, Opt: "4"})
	r, err = e.app.Dltrec(e.ctx, application.KeyEnter, "y", d.State) // upper-cased
	if err != nil || r.Next != "SFLCTL" || r.List.Message != "Product deleted" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, found := e.get(1); found {
		t.Fatal("not deleted")
	}
	// conflict: another session changes the record while the confirmation is up
	d = e.mustChoose(r, application.RowIn{Prd: 2, Opt: "4"})
	shown, _ := e.get(2)
	other := shown
	other.Onor = 8
	if ok, err := e.repo.Update(e.ctx, shown, other); err != nil || !ok {
		t.Fatal(ok, err)
	}
	c, err := e.app.Dltrec(e.ctx, application.KeyEnter, "Y", d.State)
	if err != nil || c.Next != "DLTREC" || c.Delete.Message != screenstate.ConflictMessage || c.Delete.Prd != 2 {
		t.Fatalf("%+v %v", c, err)
	}
	if _, found := e.get(2); !found {
		t.Fatal("deleted despite the conflict")
	}
	// deleted by the other session: MSG(1) and back to the list
	d = e.mustChoose(r, application.RowIn{Prd: 3, Opt: "4"})
	g, _ := e.get(3)
	if _, err := e.repo.Delete(e.ctx, g); err != nil {
		t.Fatal(err)
	}
	gone, err := e.app.Dltrec(e.ctx, application.KeyEnter, "Y", d.State)
	if err != nil || gone.Next != "SFLCTL" || gone.List.Message != "Product not found" {
		t.Fatalf("%+v %v", gone, err)
	}
	// VALUES(Y N): another value is refused before the program runs
	d = e.mustChoose(e.start(), application.RowIn{Prd: 2, Opt: "4"})
	if _, err := e.app.Dltrec(e.ctx, application.KeyEnter, "X", d.State); err == nil {
		t.Fatal("X accepted")
	} else if ref, ok := asRefused(err); !ok || ref.Refusal.Field != "d2conf" {
		t.Fatalf("%v", err)
	}
}

func TestSeveralOptionsRunInTheOrderOfTheRows(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Alpha", 7, 7, "1.00", 1)
	e.product(2, "Beta", 7, 7, "1.00", 1)
	e.product(3, "Gamma", 7, 7, "1.00", 1)
	d := e.mustChoose(e.start(),
		application.RowIn{Prd: 1, Opt: "2"}, application.RowIn{Prd: 2, Opt: "4"}, application.RowIn{Prd: 3, Opt: " "})
	if d.Next != "DTLREC" || d.Detail.Prd != 1 {
		t.Fatalf("%+v", d)
	}
	r, err := e.app.Dtlrec(e.ctx, validDetail(d.State))
	if err != nil || r.Next != "DLTREC" || r.Delete.Prd != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	l, err := e.app.Dltrec(e.ctx, application.KeyEnter, "Y", r.State)
	if err != nil || l.Next != "SFLCTL" || l.List.Message != "Product deleted" { // the last message stays
		t.Fatalf("%+v %v", l, err)
	}
	eq(t, names(e.page(l).Rows), []string{"Chai Tea", "Gamma"}) // Alpha was renamed, Beta deleted, Gamma had no option
}

func TestAddTakesNumberFromDataAreaAndIncrementsOnWrite(t *testing.T) {
	e := newEnv(t)
	e.base()
	o := e.start()
	a, err := e.app.Sflctl(e.ctx, application.KeyCF06, "", o.State)
	if err != nil {
		t.Fatal(err)
	}
	x := a.Detail
	if a.Next != "DTLREC" || x.Mode != "ADD" || x.Prd != 100 || x.Disc != "N" || x.Name != "" || !x.Ind40 || x.Ind41 {
		t.Fatalf("%+v", a)
	}
	if v, _ := e.fake.DataAreaValue("NWLEGDTA", "NWNXTPRD"); v != "100" {
		t.Fatalf("data area moved to %s on the screen", v)
	}
	in := validDetail(a.State)
	r, err := e.app.Dtlrec(e.ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Next != "SFLCTL" || r.List.Message != "Product added" {
		t.Fatalf("%+v", r)
	}
	p, found := e.get(100)
	if !found || p.Sup != 7 || p.Pric.Plain() != "18.50" || p.Disc != "N" {
		t.Fatalf("%+v %v", p, found)
	}
	if v, _ := e.fake.DataAreaValue("NWLEGDTA", "NWNXTPRD"); v != "101" {
		t.Fatalf("data area %s", v)
	}
	// the added product is in the list the program shows next
	eq(t, names(e.page(r).Rows), []string{"Chai Tea"})
}

func TestAddEditErrorsAndCancelLeaveDataAreaAlone(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	a, err := e.app.Sflctl(e.ctx, application.KeyCF06, "", e.start().State)
	if err != nil {
		t.Fatal(err)
	}
	in := validDetail(a.State)
	in.Name = ""
	r, err := e.app.Dtlrec(e.ctx, in)
	if err != nil || r.Next != "DTLREC" || r.Detail.Msg != "Product name is required" || !r.Detail.Ind51 || r.Detail.Mode != "ADD" || r.Detail.Prd != 100 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, found := e.get(100); found {
		t.Fatal("written")
	}
	in = validDetail(r.State)
	in.Key = application.KeyCF12
	l, err := e.app.Dtlrec(e.ctx, in)
	if err != nil || l.Next != "SFLCTL" || l.List.Message != "" {
		t.Fatalf("%+v %v", l, err)
	}
	if v, _ := e.fake.DataAreaValue("NWLEGDTA", "NWNXTPRD"); v != "100" {
		t.Fatalf("data area %s after cancel", v)
	}
}

func TestAddDuplicateNumberIsAlreadyExistsAndKeepsCounter(t *testing.T) {
	e := newEnv(t)
	e.base()
	a, err := e.app.Sflctl(e.ctx, application.KeyCF06, "", e.start().State)
	if err != nil {
		t.Fatal(err)
	}
	e.product(100, "Taken", 7, 7, "1.00", 1) // another job used the number meanwhile
	if _, err := e.app.Dtlrec(e.ctx, validDetail(a.State)); !kind(err, domainerr.AlreadyExists) {
		t.Fatalf("%v", err)
	}
	if v, _ := e.fake.DataAreaValue("NWLEGDTA", "NWNXTPRD"); v != "100" {
		t.Fatalf("data area %s", v)
	}
}

func TestAddWhenCounterIsFull(t *testing.T) {
	e := newEnv(t)
	e.base()
	if err := e.fake.DeclareDataArea("NWLEGDTA", "NWNXTPRD", 5, 0, "99999"); err != nil {
		t.Fatal(err)
	}
	a, err := e.app.Sflctl(e.ctx, application.KeyCF06, "", e.start().State)
	if err != nil || a.Detail.Prd != 99999 {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := e.app.Dtlrec(e.ctx, validDetail(a.State)); !kind(err, domainerr.FailedPrecondition) {
		t.Fatalf("%v", err)
	}
}

func TestDetailRequestRanges(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	d := e.mustChoose(e.start(), application.RowIn{Prd: 1, Opt: "2"})
	for name, mod := range map[string]func(*application.DetailIn){
		"long name":    func(i *application.DetailIn) { i.Name = string(make([]byte, 41)) },
		"long qpu":     func(i *application.DetailIn) { i.Qpu = "123456789012345678901" },
		"long disc":    func(i *application.DetailIn) { i.Disc = "YN" },
		"sup range":    func(i *application.DetailIn) { i.Sup = 100000 },
		"catg range":   func(i *application.DetailIn) { i.Catg = 1000 },
		"stock range":  func(i *application.DetailIn) { i.Stck = -100000 },
		"onor range":   func(i *application.DetailIn) { i.Onor = 100000 },
		"rolv range":   func(i *application.DetailIn) { i.Rolv = 100000 },
		"price text":   func(i *application.DetailIn) { i.Pric = "1e5" },
		"price digits": func(i *application.DetailIn) { i.Pric = "12345678.00" },
		"price scale":  func(i *application.DetailIn) { i.Pric = "1.005" },
	} {
		in := validDetail(d.State)
		mod(&in)
		if _, err := e.app.Dtlrec(e.ctx, in); !kind(err, domainerr.InvalidArgument) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// limits are accepted
	in := validDetail(d.State)
	in.Pric, in.Rolv, in.Onor, in.Stck = "9999999.99", 99999, 99999, 99999
	if r, err := e.app.Dtlrec(e.ctx, in); err != nil || r.Next != "SFLCTL" {
		t.Fatalf("%+v %v", r, err)
	}
	if p, _ := e.get(1); p.Pric.Plain() != "9999999.99" {
		t.Fatalf("%s", p.Pric.Plain())
	}
}

func TestDetailValuesRefusal(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	d := e.mustChoose(e.start(), application.RowIn{Prd: 1, Opt: "2"})
	in := validDetail(d.State)
	in.Disc = "X"
	_, err := e.app.Dtlrec(e.ctx, in)
	ref, ok := asRefused(err)
	if !ok || ref.Refusal.Field != "d1disc" {
		t.Fatalf("%v", err)
	}
	if p, _ := e.get(1); p.Stck != 39 {
		t.Fatal("written")
	}
}

func TestDatastoreFailuresAreTypedErrors(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "18.00", 39)
	o := e.start()
	e.fake.FailQuery("NWLIB.PRDMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913}) // lock timeout
	if _, err := e.app.Sflctl(e.ctx, application.KeyEnter, "X", o.State); !kind(err, domainerr.Unavailable) {
		t.Fatalf("PRDMST read: %v", err)
	}
	e.fake.FailQuery("NWLIB.PRDMST", nil)
	e.fake.FailQuery("NWLIB.SUPMST", db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
	if _, err := e.choose(o, application.RowIn{Prd: 1, Opt: "2"}); !kind(err, domainerr.Internal) {
		t.Fatalf("SUPMST read: %v", err)
	}
	e.fake.FailQuery("NWLIB.SUPMST", nil)
	e.fake.FailQuery("NWLIB.CODTBL", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, err := e.choose(o, application.RowIn{Prd: 1, Opt: "2"}); !kind(err, domainerr.Unavailable) {
		t.Fatalf("CODTBL read: %v", err)
	}
	if err := e.app.Ping(e.ctx); !kind(err, domainerr.Unavailable) { // ping reads CODTBL
		t.Fatalf("ping: %v", err)
	}
	e.fake.FailQuery("NWLIB.CODTBL", nil)
	if err := e.app.Ping(e.ctx); err != nil {
		t.Fatal(err)
	}
	// a failing write
	a, err := e.app.Sflctl(e.ctx, application.KeyCF06, "", o.State)
	if err != nil {
		t.Fatal(err)
	}
	e.fake.FailExec(db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, err := e.app.Dtlrec(e.ctx, validDetail(a.State)); !kind(err, domainerr.Unavailable) {
		t.Fatalf("write: %v", err)
	}
	e.fake.FailExec(nil)
	if v, _ := e.fake.DataAreaValue("NWLEGDTA", "NWNXTPRD"); v != "100" {
		t.Fatalf("data area %s", v)
	}
}

func TestNotRepresentableCharacterIsInvalidArgument(t *testing.T) {
	e := newEnv(t)
	e.base()
	a, err := e.app.Sflctl(e.ctx, application.KeyCF06, "", e.start().State)
	if err != nil {
		t.Fatal(err)
	}
	in := validDetail(a.State)
	in.Name = "Caf€" // the euro sign is not in CCSID 37
	if _, err := e.app.Dtlrec(e.ctx, in); !kind(err, domainerr.InvalidArgument) {
		t.Fatalf("%v", err)
	}
	if _, found := e.get(100); found {
		t.Fatal("written")
	}
	if _, err := e.app.Sflctl(e.ctx, application.KeyEnter, "€", a.State); err == nil {
		t.Fatal("euro accepted in the position field")
	}
	_ = domain.PageSize
}
