package nw100r_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"

	"milton_prism/core/services/nw100r/domain"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw100r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

const (
	enter = pb.Nw100RKey_NW100R_KEY_ENTER
	cf03  = pb.Nw100RKey_NW100R_KEY_CF03
	cf06  = pb.Nw100RKey_NW100R_KEY_CF06
	cf12  = pb.Nw100RKey_NW100R_KEY_CF12
)

var allModes = []string{"*NONE", "*CS"}

func wantCode(t *testing.T, err error, want codes.Code) {
	t.Helper()
	if status := code(err); status != want.String() {
		t.Fatalf("code %s want %s (%v)", status, want, err)
	}
}

func TestDescribeScreen_ServesTheEmbeddedDescriptor(t *testing.T) {
	e := newEnv(t, "*NONE")
	d, err := e.screen.DescribeScreen(context.Background(), &pb.Nw100RDescribeScreenRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if d.GetProgram() != "NW100R" || d.GetDisplayFile() != "NW100D" || len(d.GetFormats()) != 5 {
		t.Fatalf("%s %s %d", d.GetProgram(), d.GetDisplayFile(), len(d.GetFormats()))
	}
	if d.GetFormats()[1].GetSflPage() != 13 || d.GetFormats()[1].GetSflSize() != 500 {
		t.Fatal("SFLPAG and SFLSIZ")
	}
}

func TestProgramRpc_ReadsTheFile(t *testing.T) {
	e := newEnv(t, "*NONE")
	r, err := e.prog.Nw100R(context.Background(), &pb.Nw100RRequest{})
	if err != nil || r.GetStatus() != "OK" {
		t.Fatalf("%v %v", r, err)
	}
	e.fake.FailQuery(e.table.Qualified(), dbError("08001"))
	_, err = e.prog.Nw100R(context.Background(), &pb.Nw100RRequest{})
	wantCode(t, err, codes.Unavailable)
}

func TestStart_LoadsTheSubfileByNameInEbcdicOrder(t *testing.T) {
	for _, mode := range allModes {
		e := newEnv(t, mode)
		e.seedSimple("C0003", "ABC Traders", "Oslo", "Norway")
		e.seedSimple("C0001", "abc traders", "Lyon", "France")
		e.seedSimple("C0002", "Zebra Ltd", "Rome", "Italy")
		e.seedSimple("C0004", "1ST Choice", "Graz", "Austria")
		gone := domain.Customer{Cust: "C0005", Name: "Alpha Deleted", Stat: "D"}
		e.seed(gone, "10100", "10100")
		c := e.client()
		first := c.start()
		if first.GetNext() != "SFLCTL" || !first.GetInd_31() || !first.GetInd_32() || first.GetInd_33() || !first.GetInd_34() {
			t.Fatalf("%s: %+v", mode, first)
		}
		if first.GetScreenState() == "" || first.GetPageToken() == "" || first.GetReturnLda() == "" || len(first.GetReturnLda()) != 1024 {
			t.Fatal("state, page token and LDA are set on every response")
		}
		got := strings.Join(c.pageNames(first.GetPageToken()), "|")
		if want := "abc traders|ABC Traders|Zebra Ltd|1ST Choice"; got != want {
			t.Fatalf("%s: %q want %q", mode, got, want)
		}
	}
}

func TestStart_NoCustomersShowsTheMessageAndNoSubfile(t *testing.T) {
	e := newEnv(t, "*NONE")
	c := e.client()
	r := c.start()
	if r.GetMessage() != "No customers found" || r.GetInd_31() || !r.GetInd_32() || !r.GetInd_34() {
		t.Fatalf("%+v", r)
	}
}

func TestStart_FirstCallIsNotAKeyPress(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "One", "A", "B")
	c := e.client()
	// a CF03 on the empty state is the program starting: it shows the first screen, it does not exit
	r, err := c.sflctl(cf03, "ZZZ")
	if err != nil || r.GetNext() != "SFLCTL" || !r.GetInd_31() || r.GetC1Pos() != "" {
		t.Fatalf("%v %v", r, err)
	}
	fr, err := e.screen.Fmt01(context.Background(), &pb.Nw100RFmt01Request{})
	if err != nil || fr.GetNext() != "SFLCTL" || fr.GetShown().GetSflctl() == nil || len(fr.GetMsglin()) != 78 {
		t.Fatalf("%v %v", fr, err)
	}
	dr, err := e.screen.Dtlrec(context.Background(), &pb.Nw100RDtlrecRequest{D1Name: "ignored"})
	if err != nil || dr.GetNext() != "SFLCTL" || dr.GetShown().GetSflctl() == nil || dr.GetD1Name() != "" {
		t.Fatalf("%v %v", dr, err)
	}
	lr, err := e.screen.Dltrec(context.Background(), &pb.Nw100RDltrecRequest{D2Conf: "Y"})
	if err != nil || lr.GetNext() != "SFLCTL" || lr.GetShown().GetSflctl() == nil {
		t.Fatalf("%v %v", lr, err)
	}
	sr, err := e.screen.Sflrec(context.Background(), &pb.Nw100RSflrecRequest{Key: cf06})
	if err != nil || sr.GetNext() != "SFLCTL" || sr.GetShown().GetSflctl() == nil {
		t.Fatalf("%v %v", sr, err)
	}
}

func TestFmt01_IsWriteOnlyOnceTheProgramRuns(t *testing.T) {
	e := newEnv(t, "*NONE")
	c := e.client()
	c.start()
	_, err := e.screen.Fmt01(context.Background(), &pb.Nw100RFmt01Request{ScreenState: c.state})
	wantCode(t, err, codes.FailedPrecondition)
}

func TestPaging_ThirteenRowsAPageAndTheLastPageEnds(t *testing.T) {
	e := newEnv(t, "*NONE")
	for i := 0; i < 30; i++ {
		e.seedSimple("C"+pad4(i), "Name "+pad4(i), "City", "Country")
	}
	c := e.client()
	first := c.start()
	p1, err := c.rows(first.GetPageToken())
	if err != nil || len(p1.GetRows()) != 13 || p1.GetPageSize() != 13 || p1.GetEndOfList() || p1.GetNextPageToken() == "" || p1.GetNext() != "SFLCTL" {
		t.Fatalf("%v %v", p1, err)
	}
	p2, err := c.rows(p1.GetNextPageToken())
	if err != nil || len(p2.GetRows()) != 13 || p2.GetEndOfList() {
		t.Fatalf("%v %v", p2, err)
	}
	p3, err := c.rows(p2.GetNextPageToken())
	if err != nil || len(p3.GetRows()) != 4 || !p3.GetEndOfList() || p3.GetNextPageToken() != "" {
		t.Fatalf("%v %v", p3, err)
	}
	if p1.GetRows()[0].GetS1Name() != "Name 0000" || p2.GetRows()[0].GetS1Name() != "Name 0013" || p3.GetRows()[3].GetS1Name() != "Name 0029" {
		t.Fatal("rows in name order across pages")
	}
	exact := newEnv(t, "*NONE")
	for i := 0; i < 13; i++ {
		exact.seedSimple("C"+pad4(i), "Name "+pad4(i), "City", "Country")
	}
	ce := exact.client()
	pe, err := ce.rows(ce.start().GetPageToken())
	if err != nil || len(pe.GetRows()) != 13 || !pe.GetEndOfList() {
		t.Fatalf("13 rows is one page: %v %v", pe, err)
	}
}

func pad4(n int) string {
	s := itoa(n)
	return strings.Repeat("0", 4-len(s)) + s
}

func TestSubfile_IsCutAt500Rows(t *testing.T) {
	e := newEnv(t, "*NONE")
	for i := 0; i < 503; i++ {
		e.seedSimple("C"+pad4(i), "Name "+pad4(i), "City", "Country")
	}
	c := e.client()
	first := c.start()
	token := first.GetPageToken()
	total := 0
	for token != "" {
		r, err := c.rows(token)
		if err != nil {
			t.Fatal(err)
		}
		total += len(r.GetRows())
		token = r.GetNextPageToken()
	}
	if total != 500 {
		t.Fatalf("SFLSIZ 500: %d", total)
	}
}

func TestPositioning_ReloadsFromTheNameAndIsEbcdicOrdered(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Nord Ost Fisch", "Cuxhaven", "Germany")
	e.seedSimple("C0002", "Alfreds", "Berlin", "Germany")
	e.seedSimple("C0003", "Zebra", "Rome", "Italy")
	e.seedSimple("C0004", "NORDSEE", "Kiel", "Germany")
	c := e.client()
	c.start()
	// the display station upper-cases C1POS, and "NORD" sorts after "Nord Ost Fisch" (lower case first)
	r, err := c.sflctl(enter, "nord")
	if err != nil {
		t.Fatal(err)
	}
	if r.GetC1Pos() != "NORD" || r.GetNext() != "SFLCTL" || !r.GetInd_31() {
		t.Fatalf("%+v", r)
	}
	if got := strings.Join(c.pageNames(r.GetPageToken()), "|"); got != "NORDSEE|Zebra" {
		t.Fatalf("%q", got)
	}
	r, err = c.sflctl(enter, "NORD")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.pageNames(r.GetPageToken()), "|"); got != "NORDSEE|Zebra" {
		t.Fatalf("an unchanged C1POS runs PRCOPT and reloads: %q", got)
	}
	r, err = c.sflctl(enter, "ZZZ")
	if err != nil || r.GetInd_31() || r.GetMessage() != "No customers found" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestExitKeys_EndTheProgram(t *testing.T) {
	for _, k := range []pb.Nw100RKey{cf03, cf12} {
		e := newEnv(t, "*NONE")
		c := e.client()
		c.start()
		r, err := c.sflctl(k, "")
		if err != nil || r.GetNext() != "return" || r.GetScreenState() != "" || r.GetShown() != nil || r.GetCall() != nil {
			t.Fatalf("%v: %+v %v", k, r, err)
		}
	}
}

func TestDisplay_Option5ShowsTheProtectedRecord(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Acme Ltd", "Paris", "France")
	c := e.client()
	first := c.start()
	r, err := c.option(enter, map[string]string{"C0001": "5"})
	if err != nil {
		t.Fatal(err)
	}
	d := r.GetShown().GetDtlrec()
	if r.GetNext() != "DTLREC" || d == nil {
		t.Fatalf("%+v", r)
	}
	if d.GetD1Mode() != "DISPLAY" || !d.GetInd_40() || !d.GetInd_41() || d.GetD1Cust() != "C0001" || d.GetD1Name() != "Acme Ltd" ||
		d.GetD1Cont() != "Contact C0001" || d.GetD1Crdt() != 10199 || d.GetD1Chdt() != 20299 || d.GetD1Chus() != "OLDUSER" || d.GetMessage() != "" {
		t.Fatalf("%+v", d)
	}
	// any key ends DSPREC, even F3: it is not tested there
	back, err := c.dtlrec(cf03, map[string]string{"name": "CHANGED"})
	if err != nil || back.GetNext() != "SFLCTL" || back.GetShown().GetSflctl().GetPageToken() == "" {
		t.Fatalf("%+v %v", back, err)
	}
	if got, _ := e.stored("C0001"); got.Name != "Acme Ltd" {
		t.Fatalf("a display writes nothing: %+v", got)
	}
	_ = first
}

func TestChange_Option2RewritesTheRecord(t *testing.T) {
	for _, mode := range allModes {
		e := newEnv(t, mode)
		e.seedSimple("C0001", "Acme Ltd", "Paris", "France")
		e.seedSimple("C0002", "Other", "Rome", "Italy")
		c := e.client()
		c.start()
		r, err := c.option(enter, map[string]string{"C0001": "2"})
		if err != nil {
			t.Fatal(err)
		}
		d := r.GetShown().GetDtlrec()
		if d.GetD1Mode() != "CHANGE" || !d.GetInd_40() || d.GetInd_41() {
			t.Fatalf("%s: %+v", mode, d)
		}
		fields := map[string]string{"cust": "HACK1", "name": "Acme Holdings", "cont": "Jo", "titl": "Boss", "addr": "1 Rue", "city": "Lyon",
			"regn": "69", "post": "69001", "cnty": "France", "phon": "(04) 12-34", "fax": "04.99"}
		back, err := c.dtlrec(enter, fields)
		if err != nil {
			t.Fatal(err)
		}
		if back.GetNext() != "SFLCTL" || back.GetShown().GetSflctl().GetMessage() != "Customer changed" {
			t.Fatalf("%s: %+v", mode, back)
		}
		got, ok := e.stored("C0001")
		if !ok || got.Name != "Acme Holdings" || got.City != "Lyon" || got.Post != "69001" || got.ChUs != "TESTUSER" || got.Stat != "" {
			t.Fatalf("%s: %+v", mode, got)
		}
		if got.ChDt.Plain() != "030524" && got.ChDt.Plain() != "30524" {
			t.Fatalf("CMCHDT is UDATE: %s", got.ChDt.Plain())
		}
		if got.CrDt.Plain() != "010199" && got.CrDt.Plain() != "10199" {
			t.Fatalf("CMCRDT is kept: %s", got.CrDt.Plain())
		}
		if _, ok := e.stored("HACK1"); ok {
			t.Fatal("D1CUST is protected (DSPATR PR): what the request holds is ignored")
		}
		if other, _ := e.stored("C0002"); other.Name != "Other" {
			t.Fatal("another record was written")
		}
	}
}

func TestChange_KeepsTheCaseOfLcFieldsAndUpperCasesTheOthers(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Acme", "Paris", "France")
	c := e.client()
	c.start()
	if _, err := c.option(enter, map[string]string{"C0001": "2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.dtlrec(enter, map[string]string{"name": "Mixed Case", "cnty": "France", "post": "ab-12"}); err != nil {
		t.Fatal(err)
	}
	got, _ := e.stored("C0001")
	if got.Name != "Mixed Case" || got.Post != "AB-12" {
		t.Fatalf("D1NAME has CHECK(LC), D1POST has not: %+v", got)
	}
}

func TestChange_EditErrorsRedisplayWithTheErrmsg(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Acme", "Paris", "France")
	c := e.client()
	c.start()
	if _, err := c.option(enter, map[string]string{"C0001": "2"}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		fields map[string]string
		msg    string
		check  func(*pb.Nw100RDtlrecResponse) bool
	}{
		{map[string]string{"name": "", "cnty": "X"}, "Company name required", func(d *pb.Nw100RDtlrecResponse) bool { return d.GetInd_51() }},
		{map[string]string{"name": "A", "cnty": ""}, "Country is required", func(d *pb.Nw100RDtlrecResponse) bool { return d.GetInd_53() }},
		{map[string]string{"name": "A", "cnty": "X", "phon": "12x"}, "Phone has bad chars", func(d *pb.Nw100RDtlrecResponse) bool { return d.GetInd_54() }},
		{map[string]string{"name": "A", "cnty": "X", "fax": "+1"}, "Fax has bad chars", func(d *pb.Nw100RDtlrecResponse) bool { return d.GetInd_57() }},
		{map[string]string{"name": "", "cnty": "", "phon": "x", "fax": "y"}, "Company name required", func(d *pb.Nw100RDtlrecResponse) bool {
			return d.GetInd_51() && d.GetInd_53() && d.GetInd_54() && d.GetInd_57()
		}},
	}
	for _, tc := range cases {
		r, err := c.dtlrec(enter, tc.fields)
		if err != nil {
			t.Fatal(err)
		}
		if r.GetNext() != "DTLREC" || r.GetMessage() != tc.msg || !tc.check(r) || r.GetD1Mode() != "CHANGE" || !r.GetInd_40() {
			t.Fatalf("%v: %+v", tc.fields, r)
		}
		if r.GetD1Cust() != "C0001" || r.GetD1Chus() != "OLDUSER" || r.GetD1Crdt() != 10199 {
			t.Fatalf("the output fields stay: %+v", r)
		}
	}
	if got, _ := e.stored("C0001"); got.Name != "Acme" {
		t.Fatal("nothing is written while an edit error is up")
	}
	ok, err := c.dtlrec(enter, map[string]string{"name": "Fixed", "cnty": "France"})
	if err != nil || ok.GetNext() != "SFLCTL" {
		t.Fatalf("%+v %v", ok, err)
	}
	if got, _ := e.stored("C0001"); got.Name != "Fixed" {
		t.Fatal("saved after the fix")
	}
}

func TestChange_CancelKeysLeaveTheSubroutineOnly(t *testing.T) {
	for _, k := range []pb.Nw100RKey{cf12, cf03} {
		e := newEnv(t, "*NONE")
		e.seedSimple("C0001", "Acme", "Paris", "France")
		e.seedSimple("C0002", "Beta", "Rome", "Italy")
		c := e.client()
		c.start()
		if _, err := c.option(enter, map[string]string{"C0001": "2", "C0002": "5"}); err != nil {
			t.Fatal(err)
		}
		// CF03 or CF12 on DTLREC returns to the READC loop: the next row (option 5) is shown, the program goes on
		r, err := c.dtlrec(k, map[string]string{"name": "NOPE"})
		if err != nil {
			t.Fatal(err)
		}
		if r.GetNext() != "DTLREC" || r.GetD1Mode() != "DISPLAY" || r.GetD1Cust() != "C0002" {
			t.Fatalf("%v: %+v", k, r)
		}
		back, err := c.dtlrec(enter, nil)
		if err != nil || back.GetNext() != "SFLCTL" || back.GetShown().GetSflctl().GetMessage() != "" {
			t.Fatalf("%+v %v", back, err)
		}
		if got, _ := e.stored("C0001"); got.Name != "Acme" {
			t.Fatal("cancel writes nothing")
		}
	}
}

func TestChange_OptimisticWriteOnAConflict(t *testing.T) {
	for _, mode := range allModes {
		e := newEnv(t, mode)
		e.seedSimple("C0001", "Acme", "Paris", "France")
		c := e.client()
		c.start()
		if _, err := c.option(enter, map[string]string{"C0001": "2"}); err != nil {
			t.Fatal(err)
		}
		// a second session changes the record between the first session's screen and its Enter
		read, _ := e.stored("C0001")
		other := read
		other.Name, other.City = "Acme by other job", "Nice"
		e.otherJob(read, other)
		r, err := c.dtlrec(enter, map[string]string{"name": "Mine", "cnty": "France"})
		if err != nil {
			t.Fatal(err)
		}
		d := r.GetShown()
		if r.GetNext() != "DTLREC" || r.GetMessage() != screenstate.ConflictMessage {
			t.Fatalf("%s: %+v", mode, r)
		}
		if r.GetD1Name() != "Acme by other job" || r.GetD1City() != "Nice" || r.GetD1Mode() != "CHANGE" || d != nil {
			t.Fatalf("the same format with the current record: %+v", r)
		}
		got, _ := e.stored("C0001")
		if got.Name != "Acme by other job" {
			t.Fatalf("%s: nothing is written: %+v", mode, got)
		}
		// Enter again on the refreshed screen now succeeds
		ok, err := c.dtlrec(enter, map[string]string{"name": "Mine", "cnty": "France"})
		if err != nil || ok.GetShown().GetSflctl().GetMessage() != "Customer changed" {
			t.Fatalf("%+v %v", ok, err)
		}
	}
}

func TestChange_RecordDeletedByAnotherJobIsNotFound(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Acme", "Paris", "France")
	e.seedSimple("C0002", "Beta", "Paris", "France")
	c := e.client()
	c.start()
	if _, err := c.option(enter, map[string]string{"C0001": "2"}); err != nil {
		t.Fatal(err)
	}
	e.deleteRow("C0001")
	r, err := c.dtlrec(enter, map[string]string{"name": "Mine", "cnty": "France"})
	if err != nil || r.GetNext() != "SFLCTL" || r.GetShown().GetSflctl().GetMessage() != "Customer not found" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestOption_OnACustomerDeletedSinceTheListWasLoadedShowsNotFound(t *testing.T) {
	// The 5250 subfile still holds the row; the CHAIN of the option fails (indicator 92).
	for _, opt := range []string{"2", "4", "5"} {
		e := newEnv(t, "*NONE")
		e.seedSimple("C0001", "Acme", "Paris", "France")
		e.seedSimple("C0002", "Beta", "Paris", "France")
		c := e.client()
		c.start()
		e.deleteRow("C0001")
		r, err := c.option(enter, map[string]string{"C0001": opt})
		if err != nil {
			t.Fatal(err)
		}
		if r.GetNext() != "SFLCTL" || r.GetShown().GetSflctl().GetMessage() != "Customer not found" {
			t.Fatalf("option %s: %+v", opt, r)
		}
		if names := c.pageNames(c.page); strings.Join(names, "|") != "Beta" {
			t.Fatalf("the list is reloaded: %v", names)
		}
	}
}

func TestAdd_F6AddsACustomer(t *testing.T) {
	for _, mode := range allModes {
		e := newEnv(t, mode)
		e.seedSimple("C0001", "Acme", "Paris", "France")
		c := e.client()
		c.start()
		r, err := c.sflctl(cf06, "")
		if err != nil {
			t.Fatal(err)
		}
		d := r.GetShown().GetDtlrec()
		if r.GetNext() != "DTLREC" || d.GetD1Mode() != "ADD" || d.GetInd_40() || d.GetInd_41() || d.GetD1Crdt() != 0 || d.GetD1Chdt() != 0 || d.GetD1Chus() != "" || d.GetD1Cust() != "" {
			t.Fatalf("%s: %+v", mode, r)
		}
		// lower case in the key field is upper-cased by the display station
		back, err := c.dtlrec(enter, map[string]string{"cust": "c0009", "name": "New Co", "cnty": "Spain", "phon": "91-123"})
		if err != nil {
			t.Fatal(err)
		}
		if back.GetNext() != "SFLCTL" || back.GetShown().GetSflctl().GetMessage() != "Customer added" {
			t.Fatalf("%s: %+v", mode, back)
		}
		got, ok := e.stored("C0009")
		if !ok || got.Name != "New Co" || got.Stat != "" || got.ChUs != "TESTUSER" {
			t.Fatalf("%s: %+v", mode, got)
		}
		if got.CrDt.Plain() != "030524" && got.CrDt.Plain() != "30524" || got.CrDt.Cmp(got.ChDt) != 0 {
			t.Fatalf("CMCRDT and CMCHDT are UDATE: %s %s", got.CrDt.Plain(), got.ChDt.Plain())
		}
		names := c.pageNames(c.page)
		if strings.Join(names, "|") != "Acme|New Co" {
			t.Fatalf("the list is reloaded: %v", names)
		}
	}
}

func TestAdd_ValidationOrderAndErrmsg(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Acme", "Paris", "France")
	dead := domain.Customer{Cust: "C0002", Name: "Dead", Stat: "D"}
	e.seed(dead, "10100", "10100")
	c := e.client()
	c.start()
	if _, err := c.sflctl(cf06, ""); err != nil {
		t.Fatal(err)
	}
	r, err := c.dtlrec(enter, map[string]string{"cust": "   ", "name": "", "cnty": ""})
	if err != nil || r.GetNext() != "DTLREC" || !r.GetInd_56() || r.GetMessage() != "Customer no. required" || r.GetInd_55() || r.GetInd_51() {
		t.Fatalf("blank key first, before any edit check: %+v %v", r, err)
	}
	r, err = c.dtlrec(enter, map[string]string{"cust": "c0001", "name": "", "cnty": ""})
	if err != nil || !r.GetInd_55() || r.GetInd_56() || r.GetMessage() != "Customer already exists" || r.GetInd_51() {
		t.Fatalf("a duplicate is found before the edit checks: %+v %v", r, err)
	}
	r, err = c.dtlrec(enter, map[string]string{"cust": "C0002", "name": "Again", "cnty": "X"})
	if err != nil || !r.GetInd_55() {
		t.Fatalf("the check finds the logically deleted customers too: %+v %v", r, err)
	}
	r, err = c.dtlrec(enter, map[string]string{"cust": "C0003", "name": "", "cnty": ""})
	if err != nil || r.GetInd_55() || !r.GetInd_51() || !r.GetInd_53() || r.GetMessage() != "Company name required" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, ok := e.stored("C0003"); ok {
		t.Fatal("not written")
	}
	back, err := c.dtlrec(cf12, nil)
	if err != nil || back.GetNext() != "SFLCTL" || back.GetShown().GetSflctl().GetMessage() != "" {
		t.Fatalf("F12 leaves ADDREC: %+v %v", back, err)
	}
}

func TestAdd_ErrorIndicatorsOutliveTheScreen(t *testing.T) {
	// 55 and 56 stay on when ADDREC is left with F12 (RPG fields are static): the next DTLREC
	// written, a change screen, shows the ERRMSG of the old indicator.
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Acme", "Paris", "France")
	c := e.client()
	c.start()
	if _, err := c.sflctl(cf06, ""); err != nil {
		t.Fatal(err)
	}
	if r, err := c.dtlrec(enter, map[string]string{"cust": ""}); err != nil || !r.GetInd_56() {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := c.dtlrec(cf12, nil); err != nil {
		t.Fatal(err)
	}
	r, err := c.option(enter, map[string]string{"C0001": "2"})
	if err != nil {
		t.Fatal(err)
	}
	d := r.GetShown().GetDtlrec()
	if !d.GetInd_56() || d.GetMessage() != "Customer no. required" {
		t.Fatalf("%+v", d)
	}
}

func TestMode_MovelKeepsTheRightOfTheOldValue(t *testing.T) {
	// MOVEL 'ADD' D1MODE without the P extender leaves characters 4 to 10 of the old mode.
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Acme", "Paris", "France")
	c := e.client()
	c.start()
	if _, err := c.option(enter, map[string]string{"C0001": "5"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.dtlrec(enter, nil); err != nil {
		t.Fatal(err)
	}
	r, err := c.sflctl(cf06, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.GetShown().GetDtlrec().GetD1Mode(); got != "ADDPLAY" {
		t.Fatalf("%q", got)
	}
}

func TestAdd_TheEuroSignIsRefusedAndNothingIsWritten(t *testing.T) {
	e := newEnv(t, "*CS")
	c := e.client()
	c.start()
	if _, err := c.sflctl(cf06, ""); err != nil {
		t.Fatal(err)
	}
	_, err := c.dtlrec(enter, map[string]string{"cust": "C0001", "name": "Euro € Ltd", "cnty": "EU"})
	wantCode(t, err, codes.InvalidArgument)
	if _, ok := e.stored("C0001"); ok {
		t.Fatal("not written")
	}
}

func TestAdd_DuplicateKeyOnWriteIsAlreadyExists(t *testing.T) {
	e := newEnv(t, "*NONE")
	c := e.client()
	c.start()
	if _, err := c.sflctl(cf06, ""); err != nil {
		t.Fatal(err)
	}
	// another job writes the key after the duplicate check and before this WRITE
	e.fake.FailExec(dbError23505())
	_, err := c.dtlrec(enter, map[string]string{"cust": "C0001", "name": "A", "cnty": "B"})
	wantCode(t, err, codes.AlreadyExists)
}

func TestDelete_Option4IsALogicalDeleteAfterConfirmation(t *testing.T) {
	for _, mode := range allModes {
		e := newEnv(t, mode)
		e.seedSimple("C0001", "Acme", "Paris", "France")
		e.seedSimple("C0002", "Beta", "Rome", "Italy")
		c := e.client()
		c.start()
		r, err := c.option(enter, map[string]string{"C0001": "4"})
		if err != nil {
			t.Fatal(err)
		}
		d := r.GetShown().GetDltrec()
		if r.GetNext() != "DLTREC" || d.GetD2Cust() != "C0001" || d.GetD2Name() != "Acme" || d.GetD2Conf() != "N" {
			t.Fatalf("%s: %+v", mode, r)
		}
		// N keeps the customer
		n, err := c.dltrec(enter, "N")
		if err != nil || n.GetNext() != "SFLCTL" || n.GetShown().GetSflctl().GetMessage() != "" {
			t.Fatalf("%+v %v", n, err)
		}
		if got, _ := e.stored("C0001"); got.Stat != "" {
			t.Fatal("N deletes nothing")
		}
		if _, err := c.option(enter, map[string]string{"C0001": "4"}); err != nil {
			t.Fatal(err)
		}
		y, err := c.dltrec(enter, "y")
		if err != nil || y.GetShown().GetSflctl().GetMessage() != "Customer deleted" {
			t.Fatalf("%s: %+v %v", mode, y, err)
		}
		got, ok := e.stored("C0001")
		if !ok || got.Stat != "D" || got.ChUs != "TESTUSER" || got.Name != "Acme" || (got.ChDt.Plain() != "030524" && got.ChDt.Plain() != "30524") {
			t.Fatalf("%s: the record stays with status D: %+v", mode, got)
		}
		if names := c.pageNames(c.page); strings.Join(names, "|") != "Beta" {
			t.Fatalf("a deleted customer leaves the list: %v", names)
		}
	}
}

func TestDelete_F12CancelsAndAnInvalidAnswerIsRefusedByTheDisplayStation(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Acme", "Paris", "France")
	c := e.client()
	c.start()
	if _, err := c.option(enter, map[string]string{"C0001": "4"}); err != nil {
		t.Fatal(err)
	}
	_, err := c.dltrec(enter, "X")
	wantCode(t, err, codes.InvalidArgument)
	field, state, ok := screengrpc.StateOf(err)
	if !ok || field != "d2conf" || state == "" {
		t.Fatalf("%v %v %v", field, state, ok)
	}
	if !strings.Contains(err.Error(), screenstate.InvalidValueMessage) {
		t.Fatal(err)
	}
	c.state = state // the client sends the new state with its next call
	r, err := c.dltrec(cf12, "N")
	if err != nil || r.GetNext() != "SFLCTL" {
		t.Fatalf("%+v %v", r, err)
	}
	if got, _ := e.stored("C0001"); got.Stat != "" {
		t.Fatal("cancel deletes nothing")
	}
}

func TestDelete_OptimisticWriteOnAConflict(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seedSimple("C0001", "Acme", "Paris", "France")
	e.seedSimple("C0002", "Beta", "Paris", "France")
	c := e.client()
	c.start()
	if _, err := c.option(enter, map[string]string{"C0001": "4"}); err != nil {
		t.Fatal(err)
	}
	read, _ := e.stored("C0001")
	other := read
	other.Name = "Acme Renamed"
	e.otherJob(read, other)
	r, err := c.dltrec(enter, "Y")
	if err != nil {
		t.Fatal(err)
	}
	if r.GetNext() != "DLTREC" || r.GetMessage() != screenstate.ConflictMessage || r.GetD2Name() != "Acme Renamed" || r.GetD2Conf() != "N" {
		t.Fatalf("%+v", r)
	}
	if got, _ := e.stored("C0001"); got.Stat != "" {
		t.Fatal("nothing is written")
	}
	y, err := c.dltrec(enter, "Y")
	if err != nil || y.GetShown().GetSflctl().GetMessage() != "Customer deleted" {
		t.Fatalf("%+v %v", y, err)
	}
}

func TestDelete_RecordGoneIsNotFound(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Acme", "Paris", "France")
	e.seedSimple("C0002", "Beta", "Paris", "France")
	c := e.client()
	c.start()
	if _, err := c.option(enter, map[string]string{"C0001": "4"}); err != nil {
		t.Fatal(err)
	}
	e.deleteRow("C0001")
	r, err := c.dltrec(enter, "Y")
	if err != nil || r.GetShown().GetSflctl().GetMessage() != "Customer not found" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestOptions_RowsAreProcessedInSubfileOrderAcrossScreens(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Alpha", "A", "X")
	e.seedSimple("C0002", "Beta", "B", "X")
	e.seedSimple("C0003", "Gamma", "C", "X")
	e.seedSimple("C0004", "Delta2", "D", "X")
	c := e.client()
	c.start()
	// rows sent in another order than the page; options 3 are not in VALUES
	r, err := c.option(enter, map[string]string{"C0003": "5", "C0001": "4", "C0002": "2"})
	if err != nil {
		t.Fatal(err)
	}
	// page order is Alpha, Beta, Delta2, Gamma: Alpha (4) first
	if r.GetNext() != "DLTREC" || r.GetShown().GetDltrec().GetD2Cust() != "C0001" {
		t.Fatalf("%+v", r)
	}
	r2, err := c.dltrec(enter, "N")
	if err != nil {
		t.Fatal(err)
	}
	if r2.GetNext() != "DTLREC" || r2.GetShown().GetDtlrec().GetD1Mode() != "CHANGE" || r2.GetShown().GetDtlrec().GetD1Cust() != "C0002" {
		t.Fatalf("%+v", r2)
	}
	r3, err := c.dtlrec(cf12, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r3.GetD1Mode() != "DISPLAY" || r3.GetD1Cust() != "C0003" {
		t.Fatalf("%+v", r3)
	}
	r4, err := c.dtlrec(enter, nil)
	if err != nil || r4.GetNext() != "SFLCTL" {
		t.Fatalf("%+v %v", r4, err)
	}
}

func TestOptions_ValuesRefuseAnOptionNotInTheList(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Alpha", "A", "X")
	c := e.client()
	c.start()
	for _, opt := range []string{"3", "X", "1"} {
		_, err := c.option(enter, map[string]string{"C0001": opt})
		wantCode(t, err, codes.InvalidArgument)
		if _, _, ok := screengrpc.StateOf(err); !ok {
			t.Fatalf("a refusal carries the new state: %v", err)
		}
	}
	// the refused read left the program where it was: a valid option still works
	r, err := c.option(enter, map[string]string{"C0001": "5"})
	if err != nil || r.GetNext() != "DTLREC" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestOptions_ABlankOrUnchangedRowDoesNothing(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Alpha", "A", "X")
	c := e.client()
	c.start()
	r, err := c.option(enter, map[string]string{"C0001": " "})
	if err != nil || r.GetNext() != "SFLCTL" || r.GetShown().GetSflctl() == nil {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestOption8_CallsNw610rThroughTheLda(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Alpha", "A", "X")
	e.seedSimple("C0002", "Beta", "B", "X")
	c := e.client()
	c.lda = "12345" + "tail of the area"
	c.start()
	if !strings.HasPrefix(c.lda, "12345tail of the area") || len(c.lda) != 1024 {
		t.Fatalf("the LDA the caller left is kept: %q", c.lda[:30])
	}
	r, err := c.option(enter, map[string]string{"C0001": "8", "C0002": "5"})
	if err != nil {
		t.Fatal(err)
	}
	call := r.GetCall().GetNw610R()
	if call == nil || r.GetNext() != "" || r.GetShown() != nil || r.GetCall().GetNw520R() != nil {
		t.Fatalf("%+v", r)
	}
	if !strings.HasPrefix(call.GetLda(), "C0001tail of the area") || len(call.GetLda()) != 1024 || r.GetReturnLda() != call.GetLda() {
		t.Fatalf("MOVEL S1CUST LDCUST, OUT LDA: %q", call.GetLda()[:25])
	}
	// NW610R leaves its own value in the LDA; the work NW100R was doing goes on after the CALL
	back, err := c.resume(&pb.Nw100RCall{Nw610R: &pb.Nw100RCallNw610R{Lda: "returned by NW610R"}})
	if err != nil {
		t.Fatal(err)
	}
	d := back.GetShown().GetDtlrec()
	if back.GetNext() != "DTLREC" || d.GetD1Cust() != "C0002" || d.GetD1Mode() != "DISPLAY" {
		t.Fatalf("%+v", back)
	}
	if !strings.HasPrefix(back.GetReturnLda(), "returned by NW610R") || len(back.GetReturnLda()) != 1024 {
		t.Fatalf("the called program's LDA replaces lda: %q", back.GetReturnLda()[:20])
	}
	end, err := c.dtlrec(enter, nil)
	if err != nil || end.GetNext() != "SFLCTL" || !strings.HasPrefix(end.GetReturnLda(), "returned by NW610R") {
		t.Fatalf("%+v %v", end, err)
	}
}

func TestOption9_CallsNw520rWithTheCustomer(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Alpha", "A", "X")
	c := e.client()
	c.start()
	r, err := c.option(enter, map[string]string{"C0001": "9"})
	if err != nil {
		t.Fatal(err)
	}
	if r.GetCall().GetNw520R().GetPcust() != "C0001" || r.GetCall().GetNw610R() != nil || r.GetNext() != "" {
		t.Fatalf("%+v", r)
	}
	back, err := c.resume(&pb.Nw100RCall{Nw520R: &pb.Nw100RCallNw520R{Pcust: "C0001"}})
	if err != nil || back.GetNext() != "SFLCTL" || back.GetShown().GetSflctl().GetPageToken() == "" || !back.GetShown().GetSflctl().GetInd_31() {
		t.Fatalf("%+v %v", back, err)
	}
}

func TestResume_Refusals(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Alpha", "A", "X")
	c := e.client()
	first := c.start()
	_, err := c.resume(nil)
	wantCode(t, err, codes.FailedPrecondition)
	_, err = e.screen.Resume(context.Background(), &pb.Nw100RResumeRequest{})
	wantCode(t, err, codes.InvalidArgument)
	if _, err := c.option(enter, map[string]string{"C0001": "9"}); err != nil {
		t.Fatal(err)
	}
	_, err = c.resume(&pb.Nw100RCall{Nw610R: &pb.Nw100RCallNw610R{Lda: "x"}})
	wantCode(t, err, codes.InvalidArgument)
	_, err = c.resume(&pb.Nw100RCall{Nw520R: &pb.Nw100RCallNw520R{Pcust: "TOOLONG"}})
	wantCode(t, err, codes.InvalidArgument)
	_, err = c.resume(&pb.Nw100RCall{Nw520R: &pb.Nw100RCallNw520R{Pcust: "C0001"}, Nw610R: &pb.Nw100RCallNw610R{}})
	wantCode(t, err, codes.InvalidArgument)
	_ = first
	// the screens are not reachable while the program waits for the other program
	_, err = c.sflctl(enter, "")
	wantCode(t, err, codes.FailedPrecondition)
}

func TestErrors_StateTokenAndFieldStatusCodes(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Alpha", "A", "X")
	c := e.client()
	first := c.start()
	ctx := context.Background()

	_, err := e.screen.Sflctl(ctx, &pb.Nw100RSflctlRequest{ScreenState: "garbage"})
	wantCode(t, err, codes.InvalidArgument)
	tampered := c.state[:len(c.state)-3] + "AAA"
	_, err = e.screen.Sflctl(ctx, &pb.Nw100RSflctlRequest{ScreenState: tampered})
	wantCode(t, err, codes.InvalidArgument)
	_, err = c.sflctl(enter, strings.Repeat("x", 21))
	wantCode(t, err, codes.InvalidArgument)
	_, err = c.rows("garbage")
	wantCode(t, err, codes.InvalidArgument)
	_, err = c.rows("")
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.screen.Sflctl(ctx, &pb.Nw100RSflctlRequest{Lda: strings.Repeat("x", 1025)})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.screen.Sflctl(ctx, &pb.Nw100RSflctlRequest{Key: pb.Nw100RKey(99)})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.screen.Sflrec(ctx, &pb.Nw100RSflrecRequest{Key: pb.Nw100RKey(99)})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.screen.Dtlrec(ctx, &pb.Nw100RDtlrecRequest{Key: pb.Nw100RKey(99)})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.screen.Dltrec(ctx, &pb.Nw100RDltrecRequest{Key: pb.Nw100RKey(99)})
	wantCode(t, err, codes.InvalidArgument)
	_, err = e.screen.Fmt01(ctx, &pb.Nw100RFmt01Request{Key: pb.Nw100RKey(99)})
	wantCode(t, err, codes.InvalidArgument)

	// wrong screen
	_, err = c.dtlrec(enter, nil)
	wantCode(t, err, codes.FailedPrecondition)
	_, err = c.dltrec(enter, "Y")
	wantCode(t, err, codes.FailedPrecondition)
	// a row with no usable customer number, a field that is too long, an option longer than one character
	_, err = c.option(enter, map[string]string{"TOOLONG": "5"})
	wantCode(t, err, codes.InvalidArgument)
	_, err = c.option(enter, map[string]string{"": "5"})
	wantCode(t, err, codes.InvalidArgument)
	_, err = c.option(enter, map[string]string{"C0001": "55"})
	wantCode(t, err, codes.InvalidArgument)
	if _, err := c.option(enter, map[string]string{"C0001": "2"}); err != nil {
		t.Fatal(err)
	}
	_, err = c.sflctl(enter, "")
	wantCode(t, err, codes.FailedPrecondition)
	_, err = c.dtlrec(enter, map[string]string{"name": strings.Repeat("N", 41)})
	wantCode(t, err, codes.InvalidArgument)
	_ = first
}

func TestErrors_DltrecFieldTooLong(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Alpha", "A", "X")
	c := e.client()
	c.start()
	if _, err := c.option(enter, map[string]string{"C0001": "4"}); err != nil {
		t.Fatal(err)
	}
	_, err := c.dltrec(enter, "YY")
	wantCode(t, err, codes.InvalidArgument)
}

func TestErrors_StoreFailuresMapToStatusCodes(t *testing.T) {
	e := newEnv(t, "*NONE")
	e.seedSimple("C0001", "Alpha", "A", "X")
	c := e.client()
	first := c.start()
	e.fake.FailQuery(e.table.Qualified(), dbError("08001"))
	_, err := c.sflctl(enter, "NEW")
	wantCode(t, err, codes.Unavailable)
	_, err = c.rows(first.GetPageToken())
	wantCode(t, err, codes.Unavailable)
	_, err = e.screen.Sflctl(context.Background(), &pb.Nw100RSflctlRequest{})
	wantCode(t, err, codes.Unavailable)
	_, err = c.option(enter, map[string]string{"C0001": "5"})
	wantCode(t, err, codes.Unavailable)
	e.fake.FailQuery(e.table.Qualified(), dbError("57033"))
	_, err = c.sflctl(enter, "NEW")
	wantCode(t, err, codes.Aborted)
}

func TestErrors_AFailedWriteKeepsTheScreenAndRollsBack(t *testing.T) {
	e := newEnv(t, "*CS")
	e.seedSimple("C0001", "Alpha", "A", "X")
	c := e.client()
	c.start()
	if _, err := c.option(enter, map[string]string{"C0001": "2"}); err != nil {
		t.Fatal(err)
	}
	e.fake.FailExec(dbError("08001"))
	_, err := c.dtlrec(enter, map[string]string{"name": "Changed", "cnty": "X"})
	wantCode(t, err, codes.Unavailable)
	e.fake.FailExec(nil)
	if got, _ := e.stored("C0001"); got.Name != "Alpha" {
		t.Fatal("nothing is written")
	}
	// the state the client holds is still the change screen: the same key can be sent again
	ok, err := c.dtlrec(enter, map[string]string{"name": "Changed", "cnty": "X"})
	if err != nil || ok.GetShown().GetSflctl().GetMessage() != "Customer changed" {
		t.Fatalf("%+v %v", ok, err)
	}
}
