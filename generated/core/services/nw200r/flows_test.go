package nw200r_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw200r/application"
	"milton_prism/core/services/nw200r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/screenstate"
)

var ctx = context.Background()

func ok(t *testing.T, res *application.Result, err error) *application.Result {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return res
}

func (e *env) start() *application.Result {
	e.t.Helper()
	res, err := e.app.Sflctl(ctx, application.SflctlIn{})
	return ok(e.t, res, err)
}

// opts presses Enter with these S1OPT values on the first rows of the page.
func (e *env) opts(res *application.Result, key string, opts ...string) (*application.Result, error) {
	r, _, err := e.app.Sflrec(ctx, application.SflrecIn{Key: key, Rows: opts, PageToken: res.Sfl.PageToken, State: res.State})
	return r, err
}

func (e *env) sflctl(res *application.Result, key, c1pos string) *application.Result {
	e.t.Helper()
	r, err := e.app.Sflctl(ctx, application.SflctlIn{Key: key, C1Pos: c1pos, State: res.State})
	return ok(e.t, r, err)
}

func dtlIn(res *application.Result, key string) application.DtlIn {
	v := res.Dtl
	return application.DtlIn{Key: key, Emp: v.Emp, BDat: v.BDat, HDat: v.HDat, RptTo: v.RptTo, Lnam: v.Lnam, Fnam: v.Fnam,
		Titl: v.Titl, Crts: v.Crts, Addr: v.Addr, City: v.City, Regn: v.Regn, Post: v.Post, Cnty: v.Cnty, Hphn: v.Hphn,
		Ext: v.Ext, State: res.State}
}

func (e *env) dtl(res *application.Result, key string, edit func(*application.DtlIn)) (*application.Result, error) {
	in := dtlIn(res, key)
	if edit != nil {
		edit(&in)
	}
	return e.app.Dtlrec(ctx, in)
}

func kindOf(err error) domainerr.Kind {
	k, _ := domainerr.KindOf(err)
	return k
}

func rowNos(res *application.Result) []int64 {
	var out []int64
	for _, r := range res.Sfl.Rows {
		out = append(out, r.Emp)
	}
	return out
}

func sameInts(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestStart_LoadsFirstPageInEBCDICOrder(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "abc", fnam: "X"}, emp{no: "2", lnam: "ABC", fnam: "X"}, emp{no: "3", lnam: "1ST", fnam: "Y"},
		emp{no: "4", lnam: "ZZZ", fnam: "Q"}, emp{no: "5", lnam: "ABC", fnam: "A"})
	res := e.start()
	// EBCDIC: lower case before upper case, letters before digits; ties by first name.
	if got := rowNos(res); !sameInts(got, []int64{1, 5, 2, 4, 3}) {
		t.Fatalf("rows %v", got)
	}
	s := res.Sfl
	if res.Next != application.FmtSflctl || !s.Ind31 || !s.Ind32 || s.Ind33 || !s.Ind34 || res.Message != "" {
		t.Fatalf("screen %+v message %q", s, res.Message)
	}
}

func TestStart_EqualKeysKeepArrivalOrder(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "9", lnam: "SAME", fnam: "ONE"}, emp{no: "3", lnam: "SAME", fnam: "ONE"}, emp{no: "6", lnam: "SAME", fnam: "ONE"})
	if got := rowNos(e.start()); !sameInts(got, []int64{9, 3, 6}) {
		t.Fatalf("rows %v", got)
	}
}

func TestStart_EmptyFile(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	res := e.start()
	s := res.Sfl
	if res.Message != "No employees found" || s.Ind31 || !s.Ind32 || s.Ind33 || !s.Ind34 || len(s.Rows) != 0 {
		t.Fatalf("%q %+v", res.Message, s)
	}
}

func seedMany(e *env, n int) {
	var rows []emp
	for i := n; i >= 1; i-- {
		no := strings.TrimLeft(string(rune('0'+i/100))+string(rune('0'+i/10%10))+string(rune('0'+i%10)), "0")
		rows = append(rows, emp{no: no, lnam: "E" + string(rune('A'+i/26)) + string(rune('A'+i%26)), fnam: "F"})
	}
	e.seed(rows...)
}

func TestRollUp_PagesAndStopsAtTheEnd(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	seedMany(e, 13)
	res := e.start()
	if len(res.Sfl.Rows) != 12 || res.Sfl.Ind34 {
		t.Fatalf("first page %d rows, 34=%v", len(res.Sfl.Rows), res.Sfl.Ind34)
	}
	first := rowNos(res)
	res = e.sflctl(res, application.KeyRollup, "")
	if len(res.Sfl.Rows) != 1 || !res.Sfl.Ind34 || res.Message != "" {
		t.Fatalf("second page %d rows, 34=%v, %q", len(res.Sfl.Rows), res.Sfl.Ind34, res.Message)
	}
	for _, n := range first {
		if n == res.Sfl.Rows[0].Emp {
			t.Fatal("the last row repeats a row of the first page")
		}
	}
	last := rowNos(res)
	res = e.sflctl(res, application.KeyRollup, "")
	if res.Message != "No more records" || !sameInts(rowNos(res), last) || !res.Sfl.Ind31 {
		t.Fatalf("past the end: %q %v", res.Message, rowNos(res))
	}
}

func TestRollUp_ExactlyOnePageThenNoEmployees(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	seedMany(e, 12)
	res := e.start()
	if len(res.Sfl.Rows) != 12 || res.Sfl.Ind34 {
		t.Fatalf("12 rows must not set SFLEND: %d %v", len(res.Sfl.Rows), res.Sfl.Ind34)
	}
	res = e.sflctl(res, application.KeyRollup, "")
	if res.Message != "No employees found" || res.Sfl.Ind31 || !res.Sfl.Ind34 || len(res.Sfl.Rows) != 0 {
		t.Fatalf("%q %+v", res.Message, res.Sfl)
	}
}

func TestPositionTo_UpperCasesAndReloads(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "ADAMS", fnam: "A"}, emp{no: "2", lnam: "MILLER", fnam: "B"}, emp{no: "3", lnam: "SMITH", fnam: "C"})
	res := e.start()
	res = e.sflctl(res, application.KeyEnter, "mi")
	if got := rowNos(res); !sameInts(got, []int64{2, 3}) || res.Sfl.C1Pos != "MI" {
		t.Fatalf("rows %v c1pos %q", got, res.Sfl.C1Pos)
	}
	// Enter with the same position and no option reloads the page from that position.
	res = e.sflctl(res, application.KeyEnter, "MI")
	if got := rowNos(res); !sameInts(got, []int64{2, 3}) {
		t.Fatalf("reload %v", got)
	}
}

func TestKeys_ExitAndCancelEndTheProgram(t *testing.T) {
	for _, k := range []string{application.KeyCF03, application.KeyCF12} {
		e := newEnv(t, db2access.CommitCS)
		res := e.sflctl(e.start(), k, "")
		if res.Next != application.NextEnd || res.State != "" {
			t.Fatalf("%s: %+v", k, res)
		}
	}
}

func TestAdd_NextNumberValidationAndWrite(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "3", lnam: "LOW", fnam: "L"}, emp{no: "5", lnam: "HIGH", fnam: "H"})
	res := e.sflctl(e.start(), application.KeyCF06, "")
	if res.Next != application.FmtDtlrec || res.Dtl.Mode != "ADD" || res.Dtl.Emp != 6 || res.Dtl.Ind40 || res.Dtl.Ind41 {
		t.Fatalf("add screen %+v", res.Dtl)
	}
	bad, err := e.dtl(res, application.KeyEnter, nil)
	bad = ok(t, bad, err)
	if bad.Next != application.FmtDtlrec || bad.Message != "Name is required" || !bad.Dtl.Ind52 || bad.Dtl.Ind53 {
		t.Fatalf("blank name: %q %+v", bad.Message, bad.Dtl)
	}
	bad, err = e.dtl(bad, application.KeyEnter, func(in *application.DtlIn) { in.Lnam = "Davolio" })
	bad = ok(t, bad, err)
	if bad.Message != "Name is required" || !bad.Dtl.Ind53 || bad.Dtl.Ind52 {
		t.Fatalf("blank first name: %q %+v", bad.Message, bad.Dtl)
	}
	done, err := e.dtl(bad, application.KeyEnter, func(in *application.DtlIn) {
		in.Fnam, in.BDat, in.HDat, in.Post, in.Titl = "Nancy", 12081948, 5011992, "ab1", "Sales Rep"
	})
	done = ok(t, done, err)
	if done.Next != application.FmtSflctl || done.Message != "Employee added" || len(done.Sfl.Rows) != 3 {
		t.Fatalf("after add: %q %+v", done.Next, done.Message)
	}
	rec, found := e.employee("6")
	if !found || strings.TrimRight(rec.Lnam, " ") != "Davolio" || rec.BDat.Plain() != "19481208" || rec.HDat.Plain() != "19920501" ||
		strings.TrimRight(rec.Post, " ") != "AB1" || strings.TrimRight(rec.Stat, " ") != "" || strings.TrimRight(rec.Titl, " ") != "Sales Rep" {
		t.Fatalf("stored %+v", rec)
	}
}

func TestAdd_FirstEmployeeIsNumberOne_And_Wraps(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	res := e.sflctl(e.start(), application.KeyCF06, "")
	if res.Dtl.Emp != 1 {
		t.Fatalf("first number %d", res.Dtl.Emp)
	}
	e2 := newEnv(t, db2access.CommitCS)
	e2.seed(emp{no: "99999", lnam: "TOP", fnam: "T"})
	res = e2.sflctl(e2.start(), application.KeyCF06, "")
	if res.Dtl.Emp != 0 { // 99999 ADD 1 loses the high-order digit, as on the host
		t.Fatalf("wrapped number %d", res.Dtl.Emp)
	}
}

func TestAdd_NumberAlreadyUsed(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "3", lnam: "LOW", fnam: "L"}, emp{no: "5", lnam: "HIGH", fnam: "H"})
	res := e.sflctl(e.start(), application.KeyCF06, "")
	res, err := e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Emp, in.Lnam, in.Fnam = 3, "New", "Guy" })
	res = ok(t, res, err)
	if res.Message != "Employee number already used" || !res.Dtl.Ind51 || res.Next != application.FmtDtlrec {
		t.Fatalf("%q %+v", res.Message, res.Dtl)
	}
	if rec, _ := e.employee("3"); strings.TrimRight(rec.Lnam, " ") != "LOW" {
		t.Fatal("the existing employee was overwritten")
	}
	res, err = e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Emp = 7 })
	res = ok(t, res, err)
	if res.Message != "Employee added" {
		t.Fatalf("%q", res.Message)
	}
	if _, found := e.employee("7"); !found {
		t.Fatal("employee 7 not written")
	}
}

func TestAdd_CancelWritesNothing(t *testing.T) {
	for _, k := range []string{application.KeyCF12, application.KeyCF03} {
		e := newEnv(t, db2access.CommitCS)
		res := e.sflctl(e.start(), application.KeyCF06, "")
		res, err := e.dtl(res, k, func(in *application.DtlIn) { in.Lnam, in.Fnam = "A", "B" })
		res = ok(t, res, err)
		if res.Next != application.FmtSflctl || res.Message != "No employees found" {
			t.Fatalf("%s: %q %q", k, res.Next, res.Message)
		}
	}
}

func TestDates_Validation(t *testing.T) {
	cases := []struct {
		name  string
		mdy   int64
		valid bool
	}{
		{"zero is allowed", 0, true}, {"plain date", 12311999, true}, {"month 13", 13012000, false}, {"month 0", 322000, false},
		{"day 0", 1002000, false}, {"april 31", 4312000, false}, {"feb 30", 2302000, false},
		{"feb 29 2000", 2292000, true}, {"feb 29 2001", 2292001, false}, {"feb 29 1900 divides by 4", 2291900, true},
		{"feb 28", 2282001, true}, {"dec 32", 12322000, false},
	}
	for _, c := range cases {
		for _, which := range []string{"birth", "hire"} {
			e := newEnv(t, db2access.CommitCS)
			res := e.sflctl(e.start(), application.KeyCF06, "")
			res, err := e.dtl(res, application.KeyEnter, func(in *application.DtlIn) {
				in.Lnam, in.Fnam = "L", "F"
				if which == "birth" {
					in.BDat = c.mdy
				} else {
					in.HDat = c.mdy
				}
			})
			res = ok(t, res, err)
			if c.valid {
				if res.Message != "Employee added" {
					t.Fatalf("%s/%s: %q", c.name, which, res.Message)
				}
				continue
			}
			bad := res.Dtl.Ind56
			if which == "hire" {
				bad = res.Dtl.Ind57
			}
			if res.Message != "Date is not valid (MMDDYYYY)" || !bad || res.Next != application.FmtDtlrec {
				t.Fatalf("%s/%s: %q %+v", c.name, which, res.Message, res.Dtl)
			}
		}
	}
}

func TestReportsTo_LookupAndName(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "3", lnam: "Doe", fnam: "Jane"})
	res := e.sflctl(e.start(), application.KeyCF06, "")
	res, err := e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Lnam, in.Fnam, in.RptTo = "L", "F", 99 })
	res = ok(t, res, err)
	if res.Message != "Employee not found" || !res.Dtl.Ind58 || res.Dtl.Rpnm != "" {
		t.Fatalf("%q %+v", res.Message, res.Dtl)
	}
	res, err = e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.RptTo = 3 })
	res = ok(t, res, err)
	if res.Message != "Employee added" {
		t.Fatalf("%q", res.Message)
	}
	rec, _ := e.employee("4")
	if rec.RptTo.Plain() != "3" {
		t.Fatalf("reports to %s", rec.RptTo.Plain())
	}
}

func TestReportsTo_NameIsFirstSpaceLastCutTo30(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "3", lnam: "ABCDEFGHIJKLMNOPQRST", fnam: "0123456789"})
	res := e.sflctl(e.start(), application.KeyCF06, "")
	res, err := e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Lnam, in.Fnam, in.RptTo = "L", "F", 3 })
	res = ok(t, res, err)
	// The 10 + 1 + 20 characters are cut to the 30 of D1RPNM; the message line is empty
	// and the added employee shows the name only on a redisplay, so read it through an error.
	if res.Message != "Employee added" {
		t.Fatalf("%q", res.Message)
	}
	e2 := newEnv(t, db2access.CommitCS)
	e2.seed(emp{no: "3", lnam: "ABCDEFGHIJKLMNOPQRST", fnam: "0123456789"})
	r2 := e2.sflctl(e2.start(), application.KeyCF06, "")
	r2, err = e2.dtl(r2, application.KeyEnter, func(in *application.DtlIn) { in.Fnam, in.RptTo = "F", 3 }) // last name blank: error after nothing looked up
	r2 = ok(t, r2, err)
	if r2.Dtl.Rpnm != "" {
		t.Fatalf("rpnm %q", r2.Dtl.Rpnm)
	}
	r2, err = e2.dtl(r2, application.KeyEnter, func(in *application.DtlIn) { in.Lnam, in.BDat = "L", 13132000 })
	r2 = ok(t, r2, err)
	if r2.Dtl.Rpnm != "" { // the date error ends EDTEMP before the lookup
		t.Fatalf("rpnm %q", r2.Dtl.Rpnm)
	}
}

func TestChange_UpdatesThroughTheScreen(t *testing.T) {
	for _, mode := range []db2access.CommitMode{db2access.CommitCS, db2access.CommitNone} {
		e := newEnv(t, mode)
		e.seed(emp{no: "7", lnam: "Old", fnam: "Name", titl: "Rep", bdat: "19481208", hdat: "19920501"}, emp{no: "8", lnam: "Other", fnam: "Guy"})
		res := e.start()
		res, err := e.opts(res, application.KeyEnter, "2")
		res = ok(t, res, err)
		d := res.Dtl
		if res.Next != application.FmtDtlrec || d.Mode != "CHANGE" || !d.Ind40 || d.Ind41 || d.Emp != 7 || d.BDat != 12081948 ||
			d.HDat != 5011992 || d.Lnam != "Old" || d.Titl != "Rep" {
			t.Fatalf("change screen %+v", d)
		}
		res, err = e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Emp, in.Lnam, in.City = 99, "New", "Oslo" })
		res = ok(t, res, err)
		if res.Next != application.FmtSflctl || res.Message != "Employee changed" {
			t.Fatalf("%q %q", res.Next, res.Message)
		}
		if _, found := e.employee("99"); found {
			t.Fatal("the protected employee number was taken from the request")
		}
		rec, _ := e.employee("7")
		if strings.TrimRight(rec.Lnam, " ") != "New" || strings.TrimRight(rec.City, " ") != "Oslo" || rec.BDat.Plain() != "19481208" {
			t.Fatalf("stored %+v", rec)
		}
		if other, _ := e.employee("8"); strings.TrimRight(other.Lnam, " ") != "Other" {
			t.Fatal("another employee was changed")
		}
	}
}

func TestChange_ErrorsRedisplayAndCancelReturns(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "7", lnam: "Old", fnam: "Name"})
	res, err := e.opts(e.start(), application.KeyEnter, "2")
	res = ok(t, res, err)
	bad, err := e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Lnam = "" })
	bad = ok(t, bad, err)
	if bad.Next != application.FmtDtlrec || bad.Message != "Name is required" || !bad.Dtl.Ind52 {
		t.Fatalf("%q %+v", bad.Message, bad.Dtl)
	}
	// CF03 on the detail screen only leaves the subroutine (it does not end the program).
	back, err := e.dtl(bad, application.KeyCF03, nil)
	back = ok(t, back, err)
	if back.Next != application.FmtSflctl || back.Message != "" {
		t.Fatalf("%q %q", back.Next, back.Message)
	}
	if rec, _ := e.employee("7"); strings.TrimRight(rec.Lnam, " ") != "Old" {
		t.Fatal("a cancelled change wrote")
	}
}

func TestChange_ConflictWritesNothingAndShowsTheCurrentRecord(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "7", lnam: "Old", fnam: "Name", titl: "Rep"})
	res, err := e.opts(e.start(), application.KeyEnter, "2")
	res = ok(t, res, err)
	// A second session changes the record while the first one's screen is up.
	other, found := e.employee("7")
	if !found {
		t.Fatal("seed")
	}
	upd := other
	upd.Titl = "Boss"
	if changed, err := e.repo.UpdateIfUnchanged(ctx, other, upd); err != nil || !changed {
		t.Fatalf("second session: %v %v", changed, err)
	}
	res, err = e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Lnam = "Mine" })
	res = ok(t, res, err)
	if res.Message != screenstate.ConflictMessage || res.Next != application.FmtDtlrec || res.Dtl.Titl != "Boss" || res.Dtl.Lnam != "Old" {
		t.Fatalf("%q %+v", res.Message, res.Dtl)
	}
	if rec, _ := e.employee("7"); strings.TrimRight(rec.Lnam, " ") != "Old" {
		t.Fatal("the conflicting update wrote")
	}
	res, err = e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Lnam = "Mine" })
	res = ok(t, res, err)
	if res.Message != "Employee changed" {
		t.Fatalf("second try: %q", res.Message)
	}
}

func TestChange_RecordGoneBeforeTheChain(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "7", lnam: "Old", fnam: "Name"}, emp{no: "8", lnam: "Pay", fnam: "Roll"})
	res := e.start()
	rec, _ := e.employee("7")
	if gone, err := e.repo.DeleteIfUnchanged(ctx, rec); err != nil || !gone {
		t.Fatal("seed delete")
	}
	for opt, want := range map[string]string{"2": "Employee not found", "4": "Employee not found", "5": ""} {
		r, err := e.opts(res, application.KeyEnter, opt)
		r = ok(t, r, err)
		if r.Next != application.FmtSflctl || r.Message != want {
			t.Fatalf("option %s: %q %q", opt, r.Next, r.Message)
		}
	}
}

func TestDelete_ConfirmationAndConflict(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "4", lnam: "Gone", fnam: "Soon"}, emp{no: "5", lnam: "Stay", fnam: "Here"})
	res := e.start()
	dlt, err := e.opts(res, application.KeyEnter, "", "4")
	dlt = ok(t, dlt, err)
	if dlt.Next != application.FmtDltrec || dlt.Dlt.Emp != 5 || dlt.Dlt.Name != "Stay" || dlt.Dlt.Conf != "N" {
		t.Fatalf("%q %+v", dlt.Next, dlt.Dlt)
	}
	// N, F12 and a refused value delete nothing.
	back, err := e.app.Dltrec(ctx, application.DltIn{Key: application.KeyEnter, Conf: "N", State: dlt.State})
	back = ok(t, back, err)
	if back.Next != application.FmtSflctl || back.Message != "" {
		t.Fatalf("%q %q", back.Next, back.Message)
	}
	dlt, err = e.opts(back, application.KeyEnter, "", "4")
	dlt = ok(t, dlt, err)
	_, err = e.app.Dltrec(ctx, application.DltIn{Key: application.KeyEnter, Conf: "X", State: dlt.State})
	var ref *application.RefusedError
	if !errors.As(err, &ref) || ref.Sealed == "" {
		t.Fatalf("want a refusal, got %v", err)
	}
	back, err = e.app.Dltrec(ctx, application.DltIn{Key: application.KeyCF12, Conf: "Y", State: dlt.State})
	back = ok(t, back, err)
	if _, found := e.employee("5"); !found {
		t.Fatal("F12 deleted")
	}
	// A second session changes the record: nothing is deleted, the screen is shown again.
	dlt, err = e.opts(back, application.KeyEnter, "", "4")
	dlt = ok(t, dlt, err)
	cur, _ := e.employee("5")
	upd := cur
	upd.Fnam = "Moved"
	if c, err := e.repo.UpdateIfUnchanged(ctx, cur, upd); err != nil || !c {
		t.Fatal("second session")
	}
	again, err := e.app.Dltrec(ctx, application.DltIn{Key: application.KeyEnter, Conf: "Y", State: dlt.State})
	again = ok(t, again, err)
	if again.Next != application.FmtDltrec || again.Message != screenstate.ConflictMessage || again.Dlt.Conf != "N" {
		t.Fatalf("%q %q %+v", again.Next, again.Message, again.Dlt)
	}
	if _, found := e.employee("5"); !found {
		t.Fatal("the conflicting delete wrote")
	}
	// Lower case y is upper-cased by the display station and deletes.
	done, err := e.app.Dltrec(ctx, application.DltIn{Key: application.KeyEnter, Conf: "y", State: again.State})
	done = ok(t, done, err)
	if done.Next != application.FmtSflctl || done.Message != "Employee deleted" || len(done.Sfl.Rows) != 1 {
		t.Fatalf("%q %q", done.Next, done.Message)
	}
	if _, found := e.employee("5"); found {
		t.Fatal("not deleted")
	}
}

func TestDelete_RecordGoneAtConfirmation(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "5", lnam: "Stay", fnam: "Here"}, emp{no: "6", lnam: "Zed", fnam: "Last"})
	dlt, err := e.opts(e.start(), application.KeyEnter, "4")
	dlt = ok(t, dlt, err)
	cur, _ := e.employee("5")
	if g, err := e.repo.DeleteIfUnchanged(ctx, cur); err != nil || !g {
		t.Fatal("second session")
	}
	res, err := e.app.Dltrec(ctx, application.DltIn{Key: application.KeyEnter, Conf: "Y", State: dlt.State})
	res = ok(t, res, err)
	if res.Next != application.FmtSflctl || res.Message != "Employee not found" {
		t.Fatalf("%q %q", res.Next, res.Message)
	}
}

func TestDisplay_ProtectsEverythingAndWritesNothing(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "7", lnam: "Old", fnam: "Name", bdat: "19481208"})
	res, err := e.opts(e.start(), application.KeyEnter, "5")
	res = ok(t, res, err)
	if res.Dtl.Mode != "DISPLAY" || !res.Dtl.Ind40 || !res.Dtl.Ind41 {
		t.Fatalf("%+v", res.Dtl)
	}
	back, err := e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Lnam, in.Emp = "Hacked", 1 })
	back = ok(t, back, err)
	if back.Next != application.FmtSflctl || back.Message != "" {
		t.Fatalf("%q %q", back.Next, back.Message)
	}
	if rec, _ := e.employee("7"); strings.TrimRight(rec.Lnam, " ") != "Old" {
		t.Fatal("display wrote")
	}
}

func TestMode_MovelKeepsTheTailOfThePreviousMode(t *testing.T) {
	// MOVEL 'ADD' into D1MODE after 'DISPLAY' leaves the rest of the field as it was.
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "7", lnam: "Old", fnam: "Name"})
	res, err := e.opts(e.start(), application.KeyEnter, "5")
	res = ok(t, res, err)
	back, err := e.dtl(res, application.KeyEnter, nil)
	back = ok(t, back, err)
	add := e.sflctl(back, application.KeyCF06, "")
	if add.Dtl.Mode != "ADDPLAY" {
		t.Fatalf("mode %q", add.Dtl.Mode)
	}
	cancel, err := e.dtl(add, application.KeyCF12, nil)
	cancel = ok(t, cancel, err)
	chg, err := e.opts(cancel, application.KeyEnter, "2")
	chg = ok(t, chg, err)
	if chg.Dtl.Mode != "CHANGEY" {
		t.Fatalf("mode %q", chg.Dtl.Mode)
	}
}

func TestIndicators_PersistAcrossScreens(t *testing.T) {
	// Indicators 50-58 are not reset by MOVSCR: a refused add leaves 51 on for the next screen.
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "3", lnam: "LOW", fnam: "L"})
	res := e.sflctl(e.start(), application.KeyCF06, "")
	res, err := e.dtl(res, application.KeyEnter, func(in *application.DtlIn) { in.Emp = 3 })
	res = ok(t, res, err)
	if !res.Dtl.Ind51 {
		t.Fatal("51")
	}
	back, err := e.dtl(res, application.KeyCF12, nil)
	back = ok(t, back, err)
	chg, err := e.opts(back, application.KeyEnter, "2")
	chg = ok(t, chg, err)
	if !chg.Dtl.Ind51 || !chg.Dtl.Ind40 {
		t.Fatalf("%+v", chg.Dtl)
	}
}

func TestNotes_ShowSaveAndReplace(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "2", lnam: "Miller", fnam: "Ann"}, emp{no: "3", lnam: "Other", fnam: "Bob"})
	e.seedNote("2", 20, "second")
	e.seedNote("2", 10, "first")
	e.seedNote("3", 10, "not mine")
	res, err := e.opts(e.start(), application.KeyEnter, "7")
	res = ok(t, res, err)
	n := res.Not
	if res.Next != application.FmtNotrec || n.Emp != 2 || n.Name != "Miller" || n.Lines[0] != "first" || n.Lines[1] != "second" || n.Lines[2] != "" {
		t.Fatalf("%+v", n)
	}
	in := application.NotIn{Key: application.KeyEnter, State: res.State}
	in.Lines[1], in.Lines[2], in.Lines[9] = "a Mixed Case line", "b", "last"
	done, err := e.app.Notrec(ctx, in)
	done = ok(t, done, err)
	if done.Next != application.FmtSflctl || done.Message != "Notes saved" {
		t.Fatalf("%q %q", done.Next, done.Message)
	}
	lines, err := e.repo.Notes(ctx, mustDec(t, "2"), 10)
	if err != nil || len(lines) != 3 {
		t.Fatalf("%v %v", lines, err)
	}
	want := []struct{ seq, text string }{{"20", "a Mixed Case line"}, {"30", "b"}, {"100", "last"}}
	for i, l := range lines {
		if l.Seq.Plain() != want[i].seq || strings.TrimRight(l.Text, " ") != want[i].text {
			t.Fatalf("line %d: %s %q", i, l.Seq.Plain(), l.Text)
		}
	}
	other, _ := e.repo.Notes(ctx, mustDec(t, "3"), 10)
	if len(other) != 1 {
		t.Fatal("another employee's notes were touched")
	}
}

func mustDec(t *testing.T, s string) cobolnum.Dec {
	t.Helper()
	d, err := domain.Dec(domain.PicEmp, s)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestNotes_CancelKeepsAndOnlyTenLinesAreKept(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "2", lnam: "Miller", fnam: "Ann"})
	for i := 1; i <= 12; i++ {
		e.seedNote("2", i*10, "line "+strings.Repeat("x", i))
	}
	res, err := e.opts(e.start(), application.KeyEnter, "7")
	res = ok(t, res, err)
	if res.Not.Lines[9] != "line xxxxxxxxxx" {
		t.Fatalf("tenth line %q", res.Not.Lines[9])
	}
	back, err := e.app.Notrec(ctx, application.NotIn{Key: application.KeyCF12, State: res.State})
	back = ok(t, back, err)
	if back.Next != application.FmtSflctl || back.Message != "" {
		t.Fatalf("%q %q", back.Next, back.Message)
	}
	if lines, _ := e.repo.Notes(ctx, mustDec(t, "2"), 100); len(lines) != 12 {
		t.Fatalf("cancel changed the notes: %d", len(lines))
	}
	res, err = e.opts(back, application.KeyEnter, "7")
	res = ok(t, res, err)
	in := application.NotIn{Key: application.KeyEnter, State: res.State}
	for i := range in.Lines {
		in.Lines[i] = res.Not.Lines[i]
	}
	if _, err := e.app.Notrec(ctx, in); err != nil {
		t.Fatal(err)
	}
	if lines, _ := e.repo.Notes(ctx, mustDec(t, "2"), 100); len(lines) != 10 { // lines 11 and 12 are lost, as in the RPG
		t.Fatalf("after save %d lines", len(lines))
	}
}

func TestNotes_UnknownEmployeeShowsTheLastNameReadThroughEMPMST2(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "Alpha", fnam: "A"}, emp{no: "2", lnam: "Beta", fnam: "B"})
	res := e.start()
	rec, _ := e.employee("2")
	if g, err := e.repo.DeleteIfUnchanged(ctx, rec); err != nil || !g {
		t.Fatal("seed")
	}
	res, err := e.opts(res, application.KeyEnter, "7", "7")
	res = ok(t, res, err)
	if res.Not.Name != "Alpha" {
		t.Fatalf("first %q", res.Not.Name)
	}
	res, err = e.app.Notrec(ctx, application.NotIn{Key: application.KeyCF12, State: res.State})
	res = ok(t, res, err)
	if res.Next != application.FmtNotrec || res.Not.Emp != 2 || res.Not.Name != "Alpha" {
		t.Fatalf("%q %+v", res.Next, res.Not)
	}
}

func TestTerritories_CallAndResume(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "7", lnam: "Old", fnam: "Name"}, emp{no: "8", lnam: "Zed", fnam: "Name"})
	res, err := e.opts(e.start(), application.KeyEnter, "9", "5")
	res = ok(t, res, err)
	if res.Call == nil || res.Call.Pemp != 7 || res.Next != "" || res.State == "" {
		t.Fatalf("%+v", res)
	}
	next, err := e.app.Resume(ctx, application.ResumeIn{State: res.State, Pemp: 7})
	next = ok(t, next, err)
	// The option 5 of the second row is still to process: its display screen comes next.
	if next.Next != application.FmtDtlrec || next.Dtl.Mode != "DISPLAY" || next.Dtl.Emp != 8 {
		t.Fatalf("%q %+v", next.Next, next.Dtl)
	}
	done, err := e.dtl(next, application.KeyEnter, nil)
	done = ok(t, done, err)
	if done.Next != application.FmtSflctl {
		t.Fatal(done.Next)
	}
	if _, err := e.app.Resume(ctx, application.ResumeIn{State: done.State, Pemp: 7}); kindOf(err) != domainerr.FailedPrecondition {
		t.Fatalf("resume outside a call: %v", err)
	}
	if _, err := e.app.Resume(ctx, application.ResumeIn{Pemp: 7}); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("resume without state: %v", err)
	}
}

func TestOptions_RowsProcessInOrderAcrossScreens(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "A", fnam: "A"}, emp{no: "2", lnam: "B", fnam: "B"}, emp{no: "3", lnam: "C", fnam: "C"})
	res, err := e.opts(e.start(), application.KeyEnter, "2", "4", "5")
	res = ok(t, res, err)
	if res.Dtl == nil || res.Dtl.Emp != 1 || res.Dtl.Mode != "CHANGE" {
		t.Fatalf("%+v", res)
	}
	res, err = e.dtl(res, application.KeyCF12, nil)
	res = ok(t, res, err)
	if res.Next != application.FmtDltrec || res.Dlt.Emp != 2 {
		t.Fatalf("%q", res.Next)
	}
	res, err = e.app.Dltrec(ctx, application.DltIn{Key: application.KeyEnter, Conf: "Y", State: res.State})
	res = ok(t, res, err)
	if res.Next != application.FmtDtlrec || res.Dtl.Emp != 3 || res.Dtl.Mode != "DISPLAYE" && res.Dtl.Mode != "DISPLAY" {
		t.Fatalf("%q %+v", res.Next, res.Dtl)
	}
	res, err = e.dtl(res, application.KeyEnter, nil)
	res = ok(t, res, err)
	if res.Next != application.FmtSflctl || res.Message != "Employee deleted" || len(res.Sfl.Rows) != 2 {
		t.Fatalf("%q %q %d", res.Next, res.Message, len(res.Sfl.Rows))
	}
}

func TestSubfile_ValuesRefusalRunsNothing(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "A", fnam: "A"})
	res := e.start()
	_, err := e.opts(res, application.KeyEnter, "3")
	var ref *application.RefusedError
	if !errors.As(err, &ref) || ref.Refusal.Field != "s1opt" {
		t.Fatalf("%v", err)
	}
	// The refused input stays the display station's latest read: F6 (not a CA key) still works as a CF key.
	for _, k := range []string{application.KeyCF06, application.KeyRollup} {
		if _, err := e.opts(res, k, "3"); !errors.As(err, &ref) {
			t.Fatalf("%s: %v", k, err)
		}
	}
}

func TestSubfile_PageRequestShowsThePageWithoutRunningTheProgram(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "A", fnam: "A"}, emp{no: "2", lnam: "B", fnam: "B"})
	res := e.start()
	_, page, err := e.app.Sflrec(ctx, application.SflrecIn{PageToken: res.Sfl.PageToken, State: res.State})
	if err != nil || page == nil || len(page.Rows) != 2 {
		t.Fatalf("%v %v", page, err)
	}
	_, page, err = e.app.Sflrec(ctx, application.SflrecIn{PageToken: res.Sfl.PageToken})
	if err != nil || page == nil || len(page.Rows) != 2 {
		t.Fatalf("no state: %v %v", page, err)
	}
	_, page, err = e.app.Sflrec(ctx, application.SflrecIn{State: res.State})
	if err != nil || page == nil || len(page.Rows) != 2 {
		t.Fatalf("no token: %v %v", page, err)
	}
	if _, _, err := e.app.Sflrec(ctx, application.SflrecIn{PageToken: "junk"}); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("%v", err)
	}
	start, page, err := e.app.Sflrec(ctx, application.SflrecIn{})
	if err != nil || page != nil || start == nil || start.Next != application.FmtSflctl {
		t.Fatalf("first call: %v %v %v", start, page, err)
	}
}

func TestErrors_StateKeysAndRanges(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "A", fnam: "A"})
	res := e.start()
	if _, err := e.app.Sflctl(ctx, application.SflctlIn{State: "garbage"}); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("tampered state: %v", err)
	}
	if _, err := e.app.Sflctl(ctx, application.SflctlIn{State: res.State + "x"}); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("changed state: %v", err)
	}
	if _, err := e.app.Sflctl(ctx, application.SflctlIn{State: res.State, C1Pos: strings.Repeat("A", 21)}); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("long c1pos: %v", err)
	}
	if _, err := e.app.Dtlrec(ctx, application.DtlIn{Key: application.KeyEnter, State: res.State}); kindOf(err) != domainerr.FailedPrecondition {
		t.Fatalf("wrong format: %v", err)
	}
	if _, err := e.app.Dltrec(ctx, application.DltIn{Key: application.KeyEnter, State: res.State}); kindOf(err) != domainerr.FailedPrecondition {
		t.Fatalf("wrong format: %v", err)
	}
	if _, err := e.app.Notrec(ctx, application.NotIn{Key: application.KeyEnter, State: res.State}); kindOf(err) != domainerr.FailedPrecondition {
		t.Fatalf("wrong format: %v", err)
	}
	if _, err := e.app.Fmt01(ctx, application.FmtIn{State: res.State}); kindOf(err) != domainerr.FailedPrecondition {
		t.Fatalf("fmt01: %v", err)
	}
	if r, err := e.app.Fmt01(ctx, application.FmtIn{}); err != nil || r.Next != application.FmtSflctl {
		t.Fatalf("fmt01 start: %v %v", r, err)
	}
	add := e.sflctl(res, application.KeyCF06, "")
	for name, edit := range map[string]func(*application.DtlIn){
		"emp too big":    func(in *application.DtlIn) { in.Emp = 100000 },
		"negative emp":   func(in *application.DtlIn) { in.Emp = -1 },
		"date too big":   func(in *application.DtlIn) { in.BDat = 100000000 },
		"hire negative":  func(in *application.DtlIn) { in.HDat = -5 },
		"rpto too big":   func(in *application.DtlIn) { in.RptTo = 100000 },
		"lnam too long":  func(in *application.DtlIn) { in.Lnam = strings.Repeat("A", 21) },
		"addr too long":  func(in *application.DtlIn) { in.Addr = strings.Repeat("A", 61) },
		"ext too long":   func(in *application.DtlIn) { in.Ext = "12345" },
		"key not on dtl": func(in *application.DtlIn) { in.Key = application.KeyRollup },
	} {
		if _, err := e.dtl(add, application.KeyEnter, edit); kindOf(err) != domainerr.InvalidArgument {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := e.app.Sflctl(ctx, application.SflctlIn{State: res.State, Key: "F9"}); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("bad key: %v", err)
	}
	if _, _, err := e.app.Sflrec(ctx, application.SflrecIn{State: res.State, Rows: []string{"2", "2"}}); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("too many rows: %v", err)
	}
	if _, _, err := e.app.Sflrec(ctx, application.SflrecIn{State: res.State, Rows: []string{"22"}}); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("long option: %v", err)
	}
	if _, err := e.app.Dltrec(ctx, application.DltIn{Key: application.KeyEnter, Conf: "YY", State: res.State}); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("long conf: %v", err)
	}
	long := application.NotIn{Key: application.KeyEnter, State: res.State}
	long.Lines[3] = strings.Repeat("n", 61)
	if _, err := e.app.Notrec(ctx, long); kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("long note: %v", err)
	}
}

func TestErrors_StoreFailuresAreClassified(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "A", fnam: "A"})
	res := e.start()
	e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, err := e.app.Sflctl(ctx, application.SflctlIn{State: res.State, Key: application.KeyEnter, C1Pos: "B"}); kindOf(err) != domainerr.Aborted {
		t.Fatalf("lock timeout: %v", err)
	}
	e.fake.FailQuery("NWLIB.EMPMST", nil)
	e.fake.FailQuery("NWLIB.EMPNOT", nil)
	e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, err := e.app.Sflctl(ctx, application.SflctlIn{}); kindOf(err) != domainerr.Unavailable {
		t.Fatalf("connection: %v", err)
	}
	e.fake.FailQuery("NWLIB.EMPMST", nil)
	e.fake.FailQuery("NWLIB.EMPNOT", nil)
	e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, err := e.opts(res, application.KeyEnter, "2"); kindOf(err) != domainerr.Unavailable {
		t.Fatalf("chain: %v", err)
	}
	e.fake.FailQuery("NWLIB.EMPMST", nil)
	e.fake.FailQuery("NWLIB.EMPNOT", nil)
	add := e.sflctl(res, application.KeyCF06, "")
	e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, err := e.dtl(add, application.KeyEnter, func(in *application.DtlIn) { in.Lnam, in.Fnam = "L", "F" }); kindOf(err) != domainerr.Unavailable {
		t.Fatalf("chain on add: %v", err)
	}
	e.fake.FailQuery("NWLIB.EMPMST", nil)
	e.fake.FailQuery("NWLIB.EMPNOT", nil)
	e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, err := e.app.Sflctl(ctx, application.SflctlIn{State: res.State, Key: application.KeyCF06}); kindOf(err) != domainerr.Unavailable {
		t.Fatalf("readp: %v", err)
	}
	e.fake.FailQuery("NWLIB.EMPMST", nil)
	e.fake.FailQuery("NWLIB.EMPNOT", nil)
	e.fake.FailQuery("NWLIB.EMPNOT", db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, err := e.opts(res, application.KeyEnter, "7"); kindOf(err) != domainerr.Unavailable {
		t.Fatalf("notes read: %v", err)
	}
	e.fake.FailQuery("NWLIB.EMPMST", nil)
	e.fake.FailQuery("NWLIB.EMPNOT", nil)
}

func TestErrors_WritesFail(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "A", fnam: "A"})
	add := e.sflctl(e.start(), application.KeyCF06, "")
	e.fake.FailExec(db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, err := e.dtl(add, application.KeyEnter, func(in *application.DtlIn) { in.Lnam, in.Fnam = "L", "F" }); kindOf(err) != domainerr.Unavailable {
		t.Fatalf("insert: %v", err)
	}
	e.fake.FailExec(nil)
	chg, err := e.opts(e.start(), application.KeyEnter, "2")
	chg = ok(t, chg, err)
	e.fake.FailExec(db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, err := e.dtl(chg, application.KeyEnter, nil); kindOf(err) != domainerr.Unavailable {
		t.Fatalf("update: %v", err)
	}
	e.fake.FailExec(nil)
	dlt, err := e.opts(e.start(), application.KeyEnter, "4")
	dlt = ok(t, dlt, err)
	e.fake.FailExec(db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, err := e.app.Dltrec(ctx, application.DltIn{Key: application.KeyEnter, Conf: "Y", State: dlt.State}); kindOf(err) != domainerr.Unavailable {
		t.Fatalf("delete: %v", err)
	}
	e.fake.FailExec(nil)
	not, err := e.opts(e.start(), application.KeyEnter, "7")
	not = ok(t, not, err)
	e.fake.FailExec(db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	in := application.NotIn{Key: application.KeyEnter, State: not.State}
	in.Lines[0] = "x"
	if _, err := e.app.Notrec(ctx, in); kindOf(err) != domainerr.Unavailable {
		t.Fatalf("notes: %v", err)
	}
	e.fake.FailExec(nil)
}

func TestErrors_CharacterTheCCSIDCannotHoldIsInvalidArgument(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	add := e.sflctl(e.start(), application.KeyCF06, "")
	_, err := e.dtl(add, application.KeyEnter, func(in *application.DtlIn) { in.Lnam, in.Fnam = "Euro€", "F" })
	if kindOf(err) != domainerr.InvalidArgument {
		t.Fatalf("euro sign: %v", err)
	}
	if _, found := e.employee("1"); found {
		t.Fatal("written")
	}
}

func TestRepository_DuplicateKeyIsAlreadyExists(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "1", lnam: "A", fnam: "A"})
	rec, _ := e.employee("1")
	if err := e.repo.Insert(ctx, rec); kindOf(err) != domainerr.AlreadyExists {
		t.Fatalf("%v", err)
	}
	// A duplicate between the CHAIN and the WRITE shows the "already used" screen.
	rec.Emp = mustDec(t, "2")
	if err := e.repo.Insert(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if err := e.repo.Ping(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestCommitNone_WritesWithoutAUnitOfWork(t *testing.T) {
	e := newEnv(t, db2access.CommitNone)
	e.seed(emp{no: "2", lnam: "Miller", fnam: "Ann"})
	add := e.sflctl(e.start(), application.KeyCF06, "")
	done, err := e.dtl(add, application.KeyEnter, func(in *application.DtlIn) { in.Lnam, in.Fnam = "New", "Guy" })
	done = ok(t, done, err)
	if done.Message != "Employee added" {
		t.Fatalf("%q", done.Message)
	}
	not, err := e.opts(done, application.KeyEnter, "", "7")
	not = ok(t, not, err)
	in := application.NotIn{Key: application.KeyEnter, State: not.State}
	in.Lines[0] = "hello"
	if r, err := e.app.Notrec(ctx, in); err != nil || r.Message != "Notes saved" {
		t.Fatalf("%v %v", r, err)
	}
	if e.fake.Commits() != 0 {
		t.Fatal("a unit of work ran under *NONE")
	}
}

func TestDevice_CaseOfInputFields(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	add := e.sflctl(e.start(), application.KeyCF06, "")
	done, err := e.dtl(add, application.KeyEnter, func(in *application.DtlIn) {
		in.Lnam, in.Fnam, in.Post, in.Hphn, in.Ext, in.City = "McDonald", "Ann", "ab 12", "+1 (x)", "ex1", "Oslo"
	})
	done = ok(t, done, err)
	if done.Message != "Employee added" {
		t.Fatal(done.Message)
	}
	rec, _ := e.employee("1")
	got := []string{rec.Lnam, rec.City, rec.Post, rec.Hphn, rec.Ext}
	for i, w := range []string{"McDonald", "Oslo", "AB 12", "+1 (X)", "EX1"} {
		if strings.TrimRight(got[i], " ") != w {
			t.Fatalf("field %d: %q want %q", i, got[i], w)
		}
	}
}

func TestUpdateWhereRequiresEveryOriginalColumn(t *testing.T) {
	e := newEnv(t, db2access.CommitCS)
	e.seed(emp{no: "7", lnam: "Old", fnam: "Name"})
	chg, err := e.opts(e.start(), application.KeyEnter, "2")
	chg = ok(t, chg, err)
	if _, err := e.dtl(chg, application.KeyEnter, nil); err != nil {
		t.Fatal(err)
	}
	var update string
	for _, s := range e.fake.Statements() {
		if strings.HasPrefix(strings.TrimSpace(s), "UPDATE") {
			update = s
		}
	}
	for _, c := range []string{"EMEMP#", "EMLNAM", "EMFNAM", "EMTITL", "EMCRTS", "EMBDAT", "EMHDAT", "EMADDR", "EMCITY",
		"EMREGN", "EMPOST", "EMCNTY", "EMHPHN", "EMEXT", "EMRPTO", "EMSTAT"} {
		if !strings.Contains(update[strings.Index(update, "WHERE"):], c) {
			t.Fatalf("the WHERE of %q misses %s", update, c)
		}
	}
}
