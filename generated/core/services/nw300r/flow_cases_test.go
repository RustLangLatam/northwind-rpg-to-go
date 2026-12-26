package nw300r

import (
	"fmt"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw300r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

func names(rows []*pb.Nw300RSflrecRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.GetS1Name())
	}
	return out
}

func eq(a, b []string) bool { return strings.Join(a, "|") == strings.Join(b, "|") }

func TestStart_EmptyFileShowsNoSuppliersMessage(t *testing.T) {
	e := newEnv(t, "*CS")
	r, err := e.scr.Fmt01(e.ctx(), &pb.Nw300RFmt01Request{})
	if err != nil {
		t.Fatal(err)
	}
	s := r.GetShown().GetSflctl()
	if r.GetNext() != "SFLCTL" || s == nil {
		t.Fatalf("next %q shown %v", r.GetNext(), r.GetShown())
	}
	if s.GetMessage() != "No suppliers found" || s.GetInd_31() || !s.GetInd_32() || s.GetInd_33() || !s.GetInd_34() {
		t.Fatalf("message %q 31=%v 32=%v 33=%v 34=%v", s.GetMessage(), s.GetInd_31(), s.GetInd_32(), s.GetInd_33(), s.GetInd_34())
	}
	if r.GetMsglin() != "No suppliers found" || r.GetScreenState() == "" {
		t.Fatalf("msglin %q", r.GetMsglin())
	}
}

func TestStart_EveryRpcWithoutStateStartsTheProgram(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Acme", "Lyon", "France", "")
	// the first call is the program starting, whatever the request says (no validation first)
	d, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, Smsup: 123456})
	if err != nil {
		t.Fatal(err)
	}
	if d.GetNext() != "SFLCTL" || d.GetShown().GetSflctl().GetInd_31() != true {
		t.Fatalf("dtlrec start: %v", d)
	}
	l, err := e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{})
	if err != nil || l.GetNext() != "SFLCTL" || l.GetShown().GetSflctl() == nil {
		t.Fatalf("dltrec start: %v %v", l, err)
	}
	s, err := e.scr.Sflrec(e.ctx(), &pb.Nw300RSflrecRequest{})
	if err != nil || s.GetNext() != "SFLCTL" || s.GetShown().GetSflctl().GetPageToken() == "" {
		t.Fatalf("sflrec start: %v %v", s, err)
	}
}

func TestPaging_EBCDICOrderAndPages(t *testing.T) {
	e := newEnv(t, "*CS")
	// EBCDIC puts lower case before upper case and letters before digits
	for i, n := range []string{"ZZZ", "1ST", "ABC", "abc", "Mid"} {
		e.seed(i+1, n, "c", "k", "")
	}
	for i := 6; i <= 20; i++ {
		e.seed(i, fmt.Sprintf("Zeta%02d", i), "c", "k", "")
	}
	st := e.start()
	p1 := e.page(st.GetPageToken(), st.GetScreenState())
	want := []string{"abc", "Mid", "Zeta06", "Zeta07", "Zeta08", "Zeta09", "Zeta10", "Zeta11", "Zeta12", "Zeta13", "Zeta14", "Zeta15", "Zeta16"}
	// Mid (M) sorts before Z and after abc; ABC (A) sits between abc and Mid
	want = []string{"abc", "ABC", "Mid", "Zeta06", "Zeta07", "Zeta08", "Zeta09", "Zeta10", "Zeta11", "Zeta12", "Zeta13", "Zeta14", "Zeta15"}
	if !eq(names(p1.GetRows()), want) || p1.GetPageSize() != 13 || p1.GetEndOfList() || p1.GetNextPageToken() == "" || p1.GetNext() != "SFLCTL" {
		t.Fatalf("page 1 %v end=%v next=%q", names(p1.GetRows()), p1.GetEndOfList(), p1.GetNext())
	}
	p2 := e.page(p1.GetNextPageToken(), st.GetScreenState())
	want2 := []string{"Zeta16", "Zeta17", "Zeta18", "Zeta19", "Zeta20", "ZZZ", "1ST"}
	if !eq(names(p2.GetRows()), want2) || !p2.GetEndOfList() || p2.GetNextPageToken() != "" {
		t.Fatalf("page 2 %v end=%v", names(p2.GetRows()), p2.GetEndOfList())
	}
}

func TestPositioning_UpperCasedAndEBCDIC(t *testing.T) {
	e := newEnv(t, "*CS")
	for i, n := range []string{"abc", "ABC", "Nord", "Nord Ost Fisch", "ZZZ", "1ST"} {
		e.seed(i+1, n, "c", "k", "")
	}
	st := e.start()
	// C1POS has no CHECK(LC): the display station upper-cases it
	r, err := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{C1Pos: "nord", ScreenState: st.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	if r.GetNext() != "SFLCTL" || r.GetC1Pos() != "NORD" {
		t.Fatalf("next %q c1pos %q", r.GetNext(), r.GetC1Pos())
	}
	p := e.page(r.GetPageToken(), r.GetScreenState())
	// no supplier is named in capitals NORD...: "Nord" is lower case after N, which sorts before NORD in EBCDIC
	if !eq(names(p.GetRows()), []string{"ZZZ", "1ST"}) {
		t.Fatalf("rows %v", names(p.GetRows()))
	}
	r2, err := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{C1Pos: "Nord", ScreenState: r.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(e.page(r2.GetPageToken(), r2.GetScreenState()).GetRows()); !eq(got, []string{"ZZZ", "1ST"}) {
		t.Fatalf("rows %v", got)
	}
}

func TestPositioning_EqualNamesKeepArrivalOrder(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(30, "Same", "third", "k", "")
	e.seed(10, "Same", "first", "k", "")
	e.seed(20, "Same", "second", "k", "")
	st := e.start()
	p := e.page(st.GetPageToken(), st.GetScreenState())
	var got []string
	for _, r := range p.GetRows() {
		got = append(got, r.GetS1City())
	}
	if !eq(got, []string{"third", "first", "second"}) {
		t.Fatalf("cities %v", got)
	}
}

func TestKeys_ExitAndCancelEndTheProgram(t *testing.T) {
	for _, k := range []pb.Nw300RKey{pb.Nw300RKey_NW300R_KEY_CF03, pb.Nw300RKey_NW300R_KEY_CF12} {
		e := newEnv(t, "*CS")
		st := e.start()
		r, err := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{Key: k, ScreenState: st.GetScreenState()})
		if err != nil {
			t.Fatal(err)
		}
		if r.GetNext() != "return" || r.GetScreenState() != "" || r.GetShown() != nil {
			t.Fatalf("key %v: next %q", k, r.GetNext())
		}
		// the rows of the page also end the program on CF12
		e.seed(1, "A", "c", "k", "")
		st = e.start()
		p := e.page(st.GetPageToken(), st.GetScreenState())
		s, err := e.choose(st.GetPageToken(), st.GetScreenState(), k, map[int64]string{1: "4"}, p.GetRows())
		if err != nil || s.GetNext() != "return" {
			t.Fatalf("sflrec %v %v", s, err)
		}
		if len(e.all()) != 1 {
			t.Fatal("a record was removed")
		}
	}
}

func TestAdd_NextNumberValidationAndWrite(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(7, "Old", "c", "k", "A")
	e.seed(41, "Newest", "c", "k", "A")
	st := e.start()
	r, err := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, ScreenState: st.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	d := r.GetShown().GetDtlrec()
	if r.GetNext() != "DTLREC" || d == nil || d.GetD1Mode() != "ADD" || d.GetSmsup() != 42 || !d.GetInd_40() || d.GetInd_41() {
		t.Fatalf("add screen: %v", r)
	}
	// every error at once: no name, no country, bad phone (letters; upper-cased by the display station)
	bad, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smphon: "12a", ScreenState: d.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	if bad.GetNext() != "DTLREC" || bad.GetMessage() != "Company name required" || !bad.GetInd_51() || !bad.GetInd_53() || !bad.GetInd_54() || bad.GetInd_57() ||
		bad.GetSmphon() != "12A" || bad.GetSmsup() != 42 || !bad.GetInd_40() || bad.GetInd_41() {
		t.Fatalf("validation screen: %v", bad)
	}
	if len(e.all()) != 2 {
		t.Fatal("a record was written on a validation error")
	}
	// only the country is missing
	c, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Acme Ltd", Smphon: "(555) 123-4567", ScreenState: bad.GetScreenState()})
	if err != nil || c.GetMessage() != "Country is required" || !c.GetInd_53() || c.GetInd_51() || c.GetInd_54() || c.GetSmname() != "Acme Ltd" {
		t.Fatalf("country screen: %v %v", c, err)
	}
	ok, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Acme Ltd", Smcnty: "Chile", Smphon: "(555) 123-4567", Smfax: "FAX-ok-any", ScreenState: c.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	s := ok.GetShown().GetSflctl()
	if ok.GetNext() != "SFLCTL" || s == nil || s.GetMessage() != "Supplier added" || !s.GetInd_31() {
		t.Fatalf("after add: %v", ok)
	}
	all := e.all()
	if len(all) != 3 || all[2].sup != "42" || all[2].name != "Acme Ltd" || all[2].cnty != "Chile" || all[2].stat != "" || all[2].phon != "(555) 123-4567" {
		t.Fatalf("file %+v", all)
	}
	// the message is shown once: the next write of FMT01 has a blank MSGLIN
	again, err := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{ScreenState: s.GetScreenState()})
	if err != nil || again.GetMessage() != "" {
		t.Fatalf("second screen %v %v", again, err)
	}
}

func TestAdd_FirstNumberIsOneAndWrapAround(t *testing.T) {
	e := newEnv(t, "*CS")
	st := e.start()
	r, err := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, ScreenState: st.GetScreenState()})
	if err != nil || r.GetShown().GetDtlrec().GetSmsup() != 1 {
		t.Fatalf("empty file: %v %v", r, err)
	}
	e2 := newEnv(t, "*CS")
	e2.seed(99999, "Top", "c", "k", "")
	st = e2.start()
	r, err = e2.scr.Sflctl(e2.ctx(), &pb.Nw300RSflctlRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, ScreenState: st.GetScreenState()})
	if err != nil || r.GetShown().GetDtlrec().GetSmsup() != 0 { // 99999 + 1 loses its high-order digit
		t.Fatalf("wrap: %v %v", r, err)
	}
}

func TestAdd_CancelWritesNothingAndReloads(t *testing.T) {
	for _, k := range []pb.Nw300RKey{pb.Nw300RKey_NW300R_KEY_CF12, pb.Nw300RKey_NW300R_KEY_CF03} {
		e := newEnv(t, "*CS")
		st := e.start()
		r, _ := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, ScreenState: st.GetScreenState()})
		c, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Key: k, Smname: "X", Smcnty: "Y", ScreenState: r.GetShown().GetDtlrec().GetScreenState()})
		if err != nil || c.GetNext() != "SFLCTL" || c.GetShown().GetSflctl().GetMessage() != "No suppliers found" || len(e.all()) != 0 {
			t.Fatalf("key %v: %v %v", k, c, err)
		}
	}
}

func TestAdd_ReloadUsesTheTypedPosition(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "c", "k", "")
	e.seed(2, "Zulu", "c", "k", "")
	st := e.start()
	r, _ := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, C1Pos: "Z", ScreenState: st.GetScreenState()})
	c, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Key: pb.Nw300RKey_NW300R_KEY_CF12, ScreenState: r.GetShown().GetDtlrec().GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	s := c.GetShown().GetSflctl()
	if s.GetC1Pos() != "Z" || !eq(names(e.page(s.GetPageToken(), s.GetScreenState()).GetRows()), []string{"Zulu"}) {
		t.Fatalf("c1pos %q", s.GetC1Pos())
	}
}

func TestAdd_DuplicateNumberIsAlreadyExists(t *testing.T) {
	e := newEnv(t, "*CS")
	st := e.start()
	r, _ := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, ScreenState: st.GetScreenState()})
	e.seed(1, "Taken meanwhile", "c", "k", "") // another job adds number 1 while the screen is up
	_, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Mine", Smcnty: "K", ScreenState: r.GetShown().GetDtlrec().GetScreenState()})
	wantCode(t, err, codes.AlreadyExists)
	if all := e.all(); len(all) != 1 || all[0].name != "Taken meanwhile" {
		t.Fatalf("file %+v", all)
	}
}

func TestAdd_CharacterTheCodePageCannotHoldIsInvalidArgument(t *testing.T) {
	e := newEnv(t, "*CS")
	st := e.start()
	r, _ := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, ScreenState: st.GetScreenState()})
	_, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Price €", Smcnty: "K", ScreenState: r.GetShown().GetDtlrec().GetScreenState()})
	wantCode(t, err, codes.InvalidArgument)
	if len(e.all()) != 0 {
		t.Fatal("written")
	}
}

// openOption starts, takes the first page and types opts.
func (e *env) openOption(opts map[int64]string) (*pb.Nw300RSflrecResponse, *pb.Nw300RSflctlResponse) {
	e.t.Helper()
	st := e.start()
	p := e.page(st.GetPageToken(), st.GetScreenState())
	r, err := e.choose(st.GetPageToken(), st.GetScreenState(), pb.Nw300RKey_NW300R_KEY_ENTER, opts, p.GetRows())
	if err != nil {
		e.t.Fatal(err)
	}
	return r, st
}

func TestChange_UpdatesRecordKeepsStatusAndSkipsEditsOnCancel(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "Lyon", "France", "A")
	e.seed(2, "Beta", "Rome", "Italy", "B")
	r, _ := e.openOption(map[int64]string{2: "2"})
	d := r.GetShown().GetDtlrec()
	if r.GetNext() != "DTLREC" || d.GetD1Mode() != "CHANGE" || d.GetSmsup() != 2 || d.GetSmname() != "Beta" || d.GetSmcity() != "Rome" || !d.GetInd_40() || d.GetInd_41() {
		t.Fatalf("change screen %v", r)
	}
	// cancel first: nothing is written and no message is shown
	c, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Key: pb.Nw300RKey_NW300R_KEY_CF12, Smname: "Changed", Smcnty: "Italy", ScreenState: d.GetScreenState()})
	if err != nil || c.GetShown().GetSflctl().GetMessage() != "" || e.all()[1].name != "Beta" {
		t.Fatalf("cancel: %v %v %+v", c, err, e.all())
	}
	r, _ = e.openOption(map[int64]string{2: "2"})
	d = r.GetShown().GetDtlrec()
	// smsup is protected (PR): the value sent is ignored; the name keeps its case (LC)
	ok, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smsup: 1, Smname: "Beta & Sons", Smcnty: "Italy", Smcity: "Milan", ScreenState: d.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	if ok.GetNext() != "SFLCTL" || ok.GetShown().GetSflctl().GetMessage() != "Supplier changed" {
		t.Fatalf("after change %v", ok)
	}
	all := e.all()
	if all[0].name != "Alpha" || all[1].name != "Beta & Sons" || all[1].city != "Milan" || all[1].stat != "B" || all[1].sup != "2" {
		t.Fatalf("file %+v", all)
	}
}

func TestChange_ValidationKeepsScreen(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "Lyon", "France", "A")
	r, _ := e.openOption(map[int64]string{1: "2"})
	d := r.GetShown().GetDtlrec()
	bad, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "", Smcnty: "France", ScreenState: d.GetScreenState()})
	if err != nil || bad.GetNext() != "DTLREC" || bad.GetMessage() != "Company name required" || !bad.GetInd_51() || bad.GetSmcnty() != "France" {
		t.Fatalf("%v %v", bad, err)
	}
	if e.all()[0].name != "Alpha" {
		t.Fatal("written on a validation error")
	}
	ok, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Alpha 2", Smcnty: "France", Smphon: "1.2-3 (4)", ScreenState: bad.GetScreenState()})
	if err != nil || ok.GetShown().GetSflctl().GetMessage() != "Supplier changed" || e.all()[0].name != "Alpha 2" {
		t.Fatalf("%v %v", ok, err)
	}
}

func TestOptions_SeveralRowsRunOneAfterTheOther(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "Lyon", "France", "")
	e.seed(2, "Beta", "Rome", "Italy", "")
	e.seed(3, "Gamma", "Oslo", "Norway", "")
	r, _ := e.openOption(map[int64]string{1: "2", 2: "5", 3: "4"})
	d1 := r.GetShown().GetDtlrec()
	if d1.GetD1Mode() != "CHANGE" || d1.GetSmsup() != 1 {
		t.Fatalf("first %v", r)
	}
	r2, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Alpha!", Smcnty: "France", ScreenState: d1.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	d2 := r2 // the next screen is the same format: the response itself carries it
	if r2.GetNext() != "DTLREC" || d2.GetD1Mode() != "DISPLAY" || d2.GetSmsup() != 2 || !d2.GetInd_40() || !d2.GetInd_41() {
		t.Fatalf("second %v", r2)
	}
	r3, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{ScreenState: d2.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	l := r3.GetShown().GetDltrec()
	if r3.GetNext() != "DLTREC" || l.GetD2Sup() != 3 || l.GetD2Name() != "Gamma" || l.GetD2Conf() != "N" {
		t.Fatalf("third %v", r3)
	}
	r4, err := e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{D2Conf: "y", ScreenState: l.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	s := r4.GetShown().GetSflctl()
	// the last message wins: MSGLIN is overwritten by each MOVEL
	if r4.GetNext() != "SFLCTL" || s.GetMessage() != "Supplier deleted" {
		t.Fatalf("end %v", r4)
	}
	all := e.all()
	if len(all) != 2 || all[0].name != "Alpha!" {
		t.Fatalf("file %+v", all)
	}
}

func TestDisplay_IgnoresTypedInput(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "Lyon", "France", "")
	r, _ := e.openOption(map[int64]string{1: "5"})
	d := r.GetShown().GetDtlrec()
	if d.GetD1Mode() != "DISPLAY" || !d.GetInd_40() || !d.GetInd_41() || d.GetSmname() != "Alpha" {
		t.Fatalf("%v", r)
	}
	c, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "HACK", ScreenState: d.GetScreenState()})
	if err != nil || c.GetNext() != "SFLCTL" || c.GetShown().GetSflctl().GetMessage() != "" || e.all()[0].name != "Alpha" {
		t.Fatalf("%v %v", c, err)
	}
}

func TestDelete_ConfirmationDecidesAndCancelLeaves(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "Lyon", "France", "")
	e.seed(2, "Beta", "Rome", "Italy", "")
	for _, tc := range []struct {
		key  pb.Nw300RKey
		conf string
		left int
		msg  string
	}{
		{pb.Nw300RKey_NW300R_KEY_ENTER, "N", 2, ""},
		{pb.Nw300RKey_NW300R_KEY_CF12, "Y", 2, ""},
		{pb.Nw300RKey_NW300R_KEY_CF03, "Y", 1, "Supplier deleted"}, // CF03 is declared but not tested: it acts as Enter
	} {
		r, _ := e.openOption(map[int64]string{1: "4"})
		l := r.GetShown().GetDltrec()
		if r.GetNext() != "DLTREC" || l.GetD2Name() != "Alpha" {
			t.Fatalf("%v", r)
		}
		c, err := e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{Key: tc.key, D2Conf: tc.conf, ScreenState: l.GetScreenState()})
		if err != nil || c.GetNext() != "SFLCTL" || c.GetShown().GetSflctl().GetMessage() != tc.msg || len(e.all()) != tc.left {
			t.Fatalf("%+v: %v %v %+v", tc, c, err, e.all())
		}
	}
}

func TestRefusal_ValuesCheckReturnsInvalidArgumentWithState(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "Lyon", "France", "")
	st := e.start()
	p := e.page(st.GetPageToken(), st.GetScreenState())
	_, err := e.choose(st.GetPageToken(), st.GetScreenState(), pb.Nw300RKey_NW300R_KEY_ENTER, map[int64]string{1: "x"}, p.GetRows())
	wantCode(t, err, codes.InvalidArgument)
	field, state, ok := screengrpc.StateOf(err)
	if !ok || field != "s1opt" || state == "" || status.Convert(err).Message() != screenstate.InvalidValueMessage {
		t.Fatalf("field %q ok=%v msg %q", field, ok, status.Convert(err).Message())
	}
	// the delete confirmation: only Y and N are accepted
	r, _ := e.openOption(map[int64]string{1: "4"})
	_, err = e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{D2Conf: "Q", ScreenState: r.GetShown().GetDltrec().GetScreenState()})
	wantCode(t, err, codes.InvalidArgument)
	if f, _, ok := screengrpc.StateOf(err); !ok || f != "d2conf" || len(e.all()) != 1 {
		t.Fatalf("field %q", f)
	}
}

func TestOptions_RecordGoneByTheTimeItsRowIsReadShowsNotFound(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "Lyon", "France", "")
	e.seed(2, "Beta", "Rome", "Italy", "")
	e.seed(3, "Gamma", "Oslo", "Norway", "")
	e.seed(4, "Delta", "Bern", "Swiss", "")
	// rows 2, 3 and 4 are chosen; while the user works on row 1's screen another job deletes them
	r, _ := e.openOption(map[int64]string{1: "2", 2: "2", 3: "4", 4: "5"})
	e.otherJobDeletes(2) // Beta
	e.otherJobDeletes(3) // Gamma
	e.otherJobDeletes(4) // Delta
	// sup 2 is Beta (name order Alpha, Beta, Delta, Gamma = 1, 2, 4, 3)
	c, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Alpha 2", Smcnty: "France", ScreenState: r.GetShown().GetDtlrec().GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	s := c.GetShown().GetSflctl()
	// the last MOVEL wins: three rows were not found, the list is not empty
	if c.GetNext() != "SFLCTL" || s.GetMessage() != "Customer not found" || !s.GetInd_31() {
		t.Fatalf("%v", c)
	}
}

func TestConflict_ChangeBySecondJobIsDetectedAndNothingIsWritten(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "Lyon", "France", "")
	r, _ := e.openOption(map[int64]string{1: "2"})
	d := r.GetShown().GetDtlrec()
	e.otherJobSets(1, "SMCITY", "Paris") // a second session changes the record while the screen is up
	c, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Mine", Smcnty: "France", Smcity: "Lyon", ScreenState: d.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	if c.GetNext() != "DTLREC" || c.GetMessage() != screenstate.ConflictMessage || c.GetSmcity() != "Paris" || c.GetSmname() != "Alpha" {
		t.Fatalf("conflict screen %v", c)
	}
	if a := e.all()[0]; a.name != "Alpha" || a.city != "Paris" {
		t.Fatalf("file %+v", a)
	}
	ok, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Mine", Smcnty: "France", Smcity: "Paris", ScreenState: c.GetScreenState()})
	if err != nil || ok.GetShown().GetSflctl().GetMessage() != "Supplier changed" || e.all()[0].name != "Mine" {
		t.Fatalf("retry %v %v", ok, err)
	}
}

func TestConflict_ChangeAndDeleteWhenTheRecordWasDeleted(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(9, "Zed", "Kiel", "Germany", "")
	e.seed(1, "Alpha", "Lyon", "France", "")
	r, _ := e.openOption(map[int64]string{1: "2"})
	e.otherJobDeletes(1)
	c, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Mine", Smcnty: "France", ScreenState: r.GetShown().GetDtlrec().GetScreenState()})
	if err != nil || c.GetNext() != "SFLCTL" || c.GetShown().GetSflctl().GetMessage() != "Customer not found" || len(e.all()) != 1 {
		t.Fatalf("%v %v", c, err)
	}
	e.seed(2, "Beta", "Rome", "Italy", "")
	r, _ = e.openOption(map[int64]string{2: "4"})
	e.otherJobDeletes(2)
	c2, err := e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{D2Conf: "Y", ScreenState: r.GetShown().GetDltrec().GetScreenState()})
	if err != nil || c2.GetNext() != "SFLCTL" || c2.GetShown().GetSflctl().GetMessage() != "Customer not found" {
		t.Fatalf("%v %v", c2, err)
	}
}

func TestConflict_DeleteOfAChangedRecordIsRefused(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(9, "Zed", "Kiel", "Germany", "")
	e.seed(1, "Alpha", "Lyon", "France", "")
	r, _ := e.openOption(map[int64]string{1: "4"})
	e.otherJobSets(1, "SMNAME", "Alpha Renamed")
	c, err := e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{D2Conf: "Y", ScreenState: r.GetShown().GetDltrec().GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	if c.GetNext() != "DLTREC" || c.GetMessage() != screenstate.ConflictMessage || c.GetD2Name() != "Alpha Renamed" || c.GetD2Conf() != "N" || len(e.all()) != 2 {
		t.Fatalf("%v", c)
	}
	ok, err := e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{D2Conf: "Y", ScreenState: c.GetScreenState()})
	if err != nil || ok.GetShown().GetSflctl().GetMessage() != "Supplier deleted" || len(e.all()) != 1 {
		t.Fatalf("%v %v", ok, err)
	}
}

func TestPaging_PastTheEndShowsTheLastPageWithSystemMessage(t *testing.T) {
	e := newEnv(t, "*CS")
	for i := 1; i <= 20; i++ {
		e.seed(i, fmt.Sprintf("N%02d", i), "c", "k", "")
	}
	st := e.start()
	p1 := e.page(st.GetPageToken(), st.GetScreenState())
	for i := 12; i <= 20; i++ {
		e.otherJobDeletes(i)
	}
	p2 := e.page(p1.GetNextPageToken(), st.GetScreenState())
	if len(p2.GetRows()) != 11 || !p2.GetEndOfList() || !strings.HasPrefix(p2.GetMessage(), "Roll up or down past the first or last record") {
		t.Fatalf("rows %d end %v msg %q", len(p2.GetRows()), p2.GetEndOfList(), p2.GetMessage())
	}
}

func TestRequests_ErrorStatusesOnTheWire(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seed(1, "Alpha", "Lyon", "France", "")
	st := e.start()
	p := e.page(st.GetPageToken(), st.GetScreenState())

	_, err := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{ScreenState: e.tamper(st.GetScreenState())})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Sflrec(e.ctx(), &pb.Nw300RSflrecRequest{PageToken: e.tamper(st.GetPageToken()), ScreenState: st.GetScreenState()})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{ScreenState: "not-a-state"})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{C1Pos: strings.Repeat("A", 21), ScreenState: st.GetScreenState()})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{Key: pb.Nw300RKey(9), ScreenState: st.GetScreenState()})
	wantCode(t, err, codes.InvalidArgument)
	// the program shows SFLCTL: a call for another format is out of turn
	_, err = e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{ScreenState: st.GetScreenState()})
	wantCode(t, err, codes.FailedPrecondition)
	_, err = e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{ScreenState: st.GetScreenState()})
	wantCode(t, err, codes.FailedPrecondition)
	_, err = e.scr.Fmt01(e.ctx(), &pb.Nw300RFmt01Request{ScreenState: st.GetScreenState()})
	wantCode(t, err, codes.FailedPrecondition)
	// rows that are not the page's rows
	_, err = e.scr.Sflrec(e.ctx(), &pb.Nw300RSflrecRequest{PageToken: st.GetPageToken(), ScreenState: st.GetScreenState(),
		Rows: []*pb.Nw300RSflrecRow{{S1Opt: "2"}, {S1Opt: "2"}}})
	wantCode(t, err, codes.Aborted)
	_, err = e.choose(st.GetPageToken(), st.GetScreenState(), pb.Nw300RKey_NW300R_KEY_ENTER, map[int64]string{1: "22"}, p.GetRows())
	wantCode(t, err, codes.InvalidArgument)

	// the detail screen: CF06 is not a key of it, the supplier number and field lengths are bounded
	r, _ := e.openOption(map[int64]string{1: "2"})
	ds := r.GetShown().GetDtlrec().GetScreenState()
	_, err = e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, ScreenState: ds})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smsup: 100000, ScreenState: ds})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smsup: -1, ScreenState: ds})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: strings.Repeat("x", 41), ScreenState: ds})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smhome: strings.Repeat("x", 81), ScreenState: ds})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{ScreenState: ds})
	wantCode(t, err, codes.FailedPrecondition)

	r, _ = e.openOption(map[int64]string{1: "4"})
	ls := r.GetShown().GetDltrec().GetScreenState()
	_, err = e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{Key: pb.Nw300RKey_NW300R_KEY_CF06, ScreenState: ls})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.scr.Dltrec(e.ctx(), &pb.Nw300RDltrecRequest{D2Conf: "YY", ScreenState: ls})
	wantCode(t, err, codes.InvalidArgument)
}

func TestDescribeScreen_ServesTheEmbeddedDescriptor(t *testing.T) {
	e := newEnv(t, "*CS")
	d, err := e.scr.DescribeScreen(e.ctx(), &pb.Nw300RDescribeScreenRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var formats []string
	for _, f := range d.GetFormats() {
		formats = append(formats, f.GetName())
	}
	if d.GetProgram() != "NW300R" || d.GetDisplayFile() != "NW300D" || !eq(formats, []string{"SFLREC", "SFLCTL", "FMT01", "DTLREC", "DLTREC"}) {
		t.Fatalf("%q %v", d.GetProgram(), formats)
	}
}

func TestProgramRpc_ReportsStoreReachability(t *testing.T) {
	e := newEnv(t, "*CS")
	r, err := e.svc.Nw300R(e.ctx(), &pb.Nw300RRequest{})
	if err != nil || r.GetStatus() != "OK" {
		t.Fatalf("%v %v", r, err)
	}
	e.fake.FailQuery(e.table.Qualified(), dbError("08001", -30080))
	_, err = e.svc.Nw300R(e.ctx(), &pb.Nw300RRequest{})
	wantCode(t, err, codes.Unavailable)
	e.fake.FailQuery(e.table.Qualified(), dbError("57033", -913))
	_, err = e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{})
	wantCode(t, err, codes.Aborted)
	e.fake.FailQuery(e.table.Qualified(), dbError("42000", -104))
	_, err = e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{})
	wantCode(t, err, codes.Internal)
}

func TestNoCommitControl_WritesGoThroughExec(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seed(1, "Alpha", "Lyon", "France", "")
	r, _ := e.openOption(map[int64]string{1: "2"})
	ok, err := e.scr.Dtlrec(e.ctx(), &pb.Nw300RDtlrecRequest{Smname: "Alpha 2", Smcnty: "France", ScreenState: r.GetShown().GetDtlrec().GetScreenState()})
	if err != nil || ok.GetShown().GetSflctl().GetMessage() != "Supplier changed" || e.all()[0].name != "Alpha 2" {
		t.Fatalf("%v %v", ok, err)
	}
}
