package nw610r_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw610r/v1"
	"milton_prism/pkg/screenstate/screengrpc"
)

func code(err error) codes.Code { return status.Code(err) }

func mustOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// start is the program's first call: FMT01 with no state.
func (e *env) start(lda string) *pb.Nw610RFmt01Response {
	e.t.Helper()
	r, err := e.screen.Fmt01(e.ctx(), &pb.Nw610RFmt01Request{Lda: lda})
	mustOK(e.t, err)
	if r.GetNext() != "SFLCTL" || r.GetShown().GetSflctl() == nil {
		e.t.Fatalf("start: next=%q shown=%v", r.GetNext(), r.GetShown())
	}
	return r
}

func (e *env) page(token, state string, rows []*pb.Nw610RSflrecRow, key pb.Nw610RKey) (*pb.Nw610RSflrecResponse, error) {
	return e.screen.Sflrec(e.ctx(), &pb.Nw610RSflrecRequest{PageToken: token, ScreenState: state, Rows: rows, Key: key})
}

func opts12(m map[int]string) []*pb.Nw610RSflrecRow {
	rows := make([]*pb.Nw610RSflrecRow, 12)
	for i := range rows {
		rows[i] = &pb.Nw610RSflrecRow{S1Opt: m[i]}
	}
	return rows
}

func ords(rows []*pb.Nw610RSflrecRow) []int64 {
	var out []int64
	for _, r := range rows {
		out = append(out, r.GetS1Ord())
	}
	return out
}

func TestDescribeScreenServesTheEmbeddedDescriptor(t *testing.T) {
	e := newEnv(t, opts{})
	d, err := e.screen.DescribeScreen(e.ctx(), &pb.Nw610RDescribeScreenRequest{})
	mustOK(t, err)
	if d.GetProgram() != "NW610R" || d.GetDisplayFile() != "NW610D" || len(d.GetFormats()) != 6 {
		t.Fatalf("descriptor: %v", d)
	}
}

func TestUnauthenticatedCallIsRefusedByTheRuntime(t *testing.T) {
	e := newEnv(t, opts{})
	_, err := e.screen.Fmt01(context.Background(), &pb.Nw610RFmt01Request{})
	if code(err) != codes.Unauthenticated {
		t.Fatalf("got %v", err)
	}
}

func TestStartLoadsAllOrdersAscendingWithCustomerNames(t *testing.T) {
	e := newEnv(t, opts{})
	r := e.start("     ")
	sc := r.GetShown().GetSflctl()
	if !sc.GetInd_31() || !sc.GetInd_32() || sc.GetInd_33() || !sc.GetInd_34() || r.GetMessage() != "" {
		t.Fatalf("indicators/message: %v", sc)
	}
	pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), nil, pb.Nw610RKey_NW610R_KEY_ENTER)
	mustOK(t, err)
	if len(pg.GetRows()) != 12 || pg.GetEndOfList() || pg.GetNextPageToken() == "" || pg.GetPageSize() != 12 || pg.GetNext() != "SFLCTL" {
		t.Fatalf("page 1: %d rows end=%v next=%q", len(pg.GetRows()), pg.GetEndOfList(), pg.GetNext())
	}
	want := []int64{1001, 1002, 1003, 1004, 2001, 2002, 2003, 2004, 2005, 2006, 2007, 2008}
	for i, w := range ords(pg.GetRows()) {
		if w != want[i] {
			t.Fatalf("order %d is %d, want %d", i, w, want[i])
		}
	}
	r0, r1, r3 := pg.GetRows()[0], pg.GetRows()[1], pg.GetRows()[3]
	if r0.GetS1Cust() != "C0001" || r0.GetS1Cnam() != "Alfreds Futterkiste" || r0.GetS1Stat() != "O" ||
		r0.GetS1Odat() != 73125 || r0.GetS1Totl() != "100.00" {
		t.Fatalf("row 1001: %v", r0)
	}
	if r1.GetS1Cnam() != "Ana Trujillo Empared" || r1.GetS1Stat() != "S" || r1.GetS1Odat() != 11524 {
		t.Fatalf("row 1002: %v", r1)
	}
	// S1CNAM is static: MOVEL '*UNKNOWN' keeps the tail of the row before (reproduced defect).
	if r3.GetS1Cnam() != "*UNKNOWNFutterkiste" {
		t.Fatalf("row 1004 name %q", r3.GetS1Cnam())
	}
	pg2, err := e.page(pg.GetNextPageToken(), pg.GetScreenState(), nil, pb.Nw610RKey_NW610R_KEY_ENTER)
	mustOK(t, err)
	if len(pg2.GetRows()) != 6 || !pg2.GetEndOfList() || pg2.GetNextPageToken() != "" || pg2.GetRows()[5].GetS1Ord() != 2014 {
		t.Fatalf("page 2: %v", ords(pg2.GetRows()))
	}
}

func TestLdaFilterReadsOneCustomerNewestFirst(t *testing.T) {
	e := newEnv(t, opts{})
	r := e.start("C0001" + strings.Repeat(" ", 100))
	sc := r.GetShown().GetSflctl()
	if sc.GetC1Cust() != "C0001" {
		t.Fatalf("c1cust %q", sc.GetC1Cust())
	}
	pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), nil, 0)
	mustOK(t, err)
	if got := ords(pg.GetRows()); len(got) != 2 || got[0] != 1003 || got[1] != 1001 || !pg.GetEndOfList() {
		t.Fatalf("rows %v", got)
	}
}

func TestChangedCustomerReloadsAndNoOrdersMessage(t *testing.T) {
	e := newEnv(t, opts{})
	sc := e.start("").GetShown().GetSflctl()
	// lower case is upper-cased by the display station before the program sees it
	r, err := e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{C1Cust: "c0002", ScreenState: sc.GetScreenState()})
	mustOK(t, err)
	if r.GetC1Cust() != "C0002" || !r.GetInd_31() {
		t.Fatalf("reload: %v", r)
	}
	pg, err := e.page(r.GetPageToken(), r.GetScreenState(), nil, 0)
	mustOK(t, err)
	if got := ords(pg.GetRows()); len(got) != 1 || got[0] != 1002 {
		t.Fatalf("rows %v", got)
	}
	r, err = e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{C1Cust: "ZZZZZ", ScreenState: r.GetScreenState()})
	mustOK(t, err)
	if r.GetMessage() != "NO ORDERS" || r.GetInd_31() || !r.GetInd_32() || !r.GetInd_34() {
		t.Fatalf("no orders: %v", r)
	}
	// the message is shown once: the next key clears MSGLIN
	r, err = e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{C1Cust: "ZZZZZ", ScreenState: r.GetScreenState()})
	mustOK(t, err)
	if r.GetMessage() != "" {
		t.Fatalf("message %q", r.GetMessage())
	}
}

func TestRefreshReloadsTheSubfile(t *testing.T) {
	e := newEnv(t, opts{})
	sc := e.start("").GetShown().GetSflctl()
	e.order("1000", "C0001", "1250101", "O", "1.00")
	r, err := e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{Key: pb.Nw610RKey_NW610R_KEY_CF05, ScreenState: sc.GetScreenState()})
	mustOK(t, err)
	pg, err := e.page(r.GetPageToken(), r.GetScreenState(), nil, 0)
	mustOK(t, err)
	if pg.GetRows()[0].GetS1Ord() != 1000 {
		t.Fatalf("rows %v", ords(pg.GetRows()))
	}
}

func TestExitAndCancelKeysEndTheProgram(t *testing.T) {
	for _, k := range []pb.Nw610RKey{pb.Nw610RKey_NW610R_KEY_CF03, pb.Nw610RKey_NW610R_KEY_CF12} {
		e := newEnv(t, opts{})
		sc := e.start("").GetShown().GetSflctl()
		r, err := e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{Key: k, ScreenState: sc.GetScreenState()})
		mustOK(t, err)
		if r.GetNext() != "return" || r.GetScreenState() != "" {
			t.Fatalf("%v: %v", k, r)
		}
		pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "4"}), k)
		mustOK(t, err)
		if pg.GetNext() != "return" {
			t.Fatalf("%v on the subfile: %v", k, pg.GetNext())
		}
		if s := e.status("1001"); s != "O" { // F3/F12 do not run the options
			t.Fatalf("status %q", s)
		}
	}
}

func (e *env) status(ord string) string {
	e.t.Helper()
	h, found, err := e.repo.GetOrder(e.ctx(), mustOrd(e.t, ord))
	mustOK(e.t, err)
	if !found {
		e.t.Fatalf("order %s not found", ord)
	}
	return h.Status
}

func TestOption4CancelsAndShippedIsRefused(t *testing.T) {
	for _, mode := range []string{"*NONE", "*CS"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t, opts{mode: mode})
			sc := e.start("").GetShown().GetSflctl()
			pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "4"}), 0)
			mustOK(t, err)
			if pg.GetMessage() != "CANCELLED" || pg.GetNext() != "SFLCTL" || e.status("1001") != "C" || e.status("1003") != "O" {
				t.Fatalf("cancel: msg=%q status=%q", pg.GetMessage(), e.status("1001"))
			}
			if pg.GetRows()[0].GetS1Stat() != "C" || pg.GetRows()[0].GetS1Opt() != "" {
				t.Fatalf("row after cancel: %v", pg.GetRows()[0])
			}
			// 1002 is shipped; then 1001 (already C) cancels again: MOVEL 'CANCELLED' keeps the tail
			// of the message the shipped row left in MSGLIN (reproduced defect).
			pg, err = e.page(sc.GetPageToken(), pg.GetScreenState(), opts12(map[int]string{1: "4", 2: "4"}), 0)
			mustOK(t, err)
			if pg.GetMessage() != "CANCELLEDrders cannot be cancelled" {
				t.Fatalf("message %q", pg.GetMessage())
			}
			if e.status("1002") != "S" || e.status("1003") != "C" {
				t.Fatal("shipped must stay, 1003 cancelled")
			}
			pg, err = e.page(sc.GetPageToken(), pg.GetScreenState(), opts12(map[int]string{1: "4"}), 0)
			mustOK(t, err)
			if pg.GetMessage() != "Shipped orders cannot be cancelled" {
				t.Fatalf("message %q", pg.GetMessage())
			}
		})
	}
}

func TestOption5ShowsTheOrderAndItsLines(t *testing.T) {
	e := newEnv(t, opts{})
	sc := e.start("").GetShown().GetSflctl()
	pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "5"}), 0)
	mustOK(t, err)
	if pg.GetNext() != "LINCTL" || pg.GetShown().GetLinctl() == nil || len(pg.GetRows()) != 0 {
		t.Fatalf("next %q", pg.GetNext())
	}
	l := pg.GetShown().GetLinctl()
	if l.GetD1Ord() != 1001 || l.GetD1Cust() != "C0001" || l.GetD1Cnam() != "Alfreds Futterkiste" || l.GetD1Odat() != 73125 ||
		l.GetD1Rdat() != 80125 || l.GetD1Sdat() != 0 || l.GetD1Stat() != "O" || l.GetD1Snam() != "Ship C0001" ||
		l.GetD1Scty() != "Berlin" || l.GetD1Scnt() != "Germany" || l.GetD1Shpv() != "2" {
		t.Fatalf("header: %v", l)
	}
	if !l.GetInd_35() || !l.GetInd_36() || l.GetInd_37() || !l.GetInd_38() {
		t.Fatalf("indicators: %v", l)
	}
	f := l.GetShown().GetDspftr()
	if f.GetD1Tot() != "38.10" || f.GetD1Frt() != "12.50" || f.GetD1Tots() != "100.00" {
		t.Fatalf("footer: %v", f)
	}
	ls, err := e.screen.Linsfl(e.ctx(), &pb.Nw610RLinsflRequest{PageToken: l.GetPageToken(), ScreenState: l.GetScreenState()})
	mustOK(t, err)
	if len(ls.GetRows()) != 2 || !ls.GetEndOfList() || ls.GetPageSize() != 9 || ls.GetNext() != "LINCTL" {
		t.Fatalf("lines: %v", ls)
	}
	a, b := ls.GetRows()[0], ls.GetRows()[1]
	if a.GetL1Lin() != 1 || a.GetL1Prd() != 10 || a.GetL1Name() != "Chai Tea Leaves Premium B" || a.GetL1Qty() != 3 ||
		a.GetL1Pric() != "10.00" || a.GetL1Disc() != "0.10" || a.GetL1Ext() != "27.00" {
		t.Fatalf("line 1: %v", a)
	}
	// L1NAME is static: *DELETED keeps the tail of the previous line's name (reproduced defect).
	if b.GetL1Lin() != 2 || b.GetL1Name() != "*DELETED Leaves Premium B" || b.GetL1Ext() != "11.10" {
		t.Fatalf("line 2: %v", b)
	}
	// Enter on LINCTL goes back to the order list.
	back, err := e.screen.Linctl(e.ctx(), &pb.Nw610RLinctlRequest{ScreenState: l.GetScreenState()})
	mustOK(t, err)
	if back.GetNext() != "SFLCTL" || back.GetShown().GetSflctl() == nil {
		t.Fatalf("back: %v", back)
	}
}

func TestKeysOnTheWrongScreenAreFailedPrecondition(t *testing.T) {
	e := newEnv(t, opts{})
	sc := e.start("C0001").GetShown().GetSflctl()
	_, err := e.screen.Linctl(e.ctx(), &pb.Nw610RLinctlRequest{ScreenState: sc.GetScreenState()})
	if code(err) != codes.FailedPrecondition {
		t.Fatalf("LINCTL key while SFLCTL is shown: %v", err)
	}
	_, err = e.screen.Dspftr(e.ctx(), &pb.Nw610RDspftrRequest{ScreenState: sc.GetScreenState()})
	if code(err) != codes.FailedPrecondition {
		t.Fatalf("DSPFTR key while SFLCTL is shown: %v", err)
	}
	_, err = e.screen.Linsfl(e.ctx(), &pb.Nw610RLinsflRequest{ScreenState: sc.GetScreenState(), PageToken: "x"})
	if code(err) != codes.FailedPrecondition {
		t.Fatalf("LINSFL key while SFLCTL is shown: %v", err)
	}
	_, err = e.screen.Fmt01(e.ctx(), &pb.Nw610RFmt01Request{ScreenState: sc.GetScreenState()})
	if code(err) != codes.FailedPrecondition {
		t.Fatalf("FMT01 key: %v", err)
	}
}

func TestOption5ThenOption6ContinuesTheReadcLoopAndPrints(t *testing.T) {
	e := newEnv(t, opts{})
	sc := e.start("").GetShown().GetSflctl()
	pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "5", 2: "6"}), 0)
	mustOK(t, err)
	l := pg.GetShown().GetLinctl()
	if pg.GetNext() != "LINCTL" || len(pg.GetSpooled()) != 0 {
		t.Fatalf("the print must wait for the display: %v", pg)
	}
	// F12 on LINCTL is Enter there: the loop goes on with row 3 (option 6)
	r, err := e.screen.Dspftr(e.ctx(), &pb.Nw610RDspftrRequest{Key: pb.Nw610RKey_NW610R_KEY_CF12, ScreenState: l.GetScreenState()})
	mustOK(t, err)
	sp := r.GetSpooled()
	if r.GetNext() != "SFLCTL" || len(sp) != 1 || sp[0].GetProgram() != "NW620R" || sp[0].GetSplfname() != "NWINVOICE" || sp[0].GetRecords() != 10 {
		t.Fatalf("print: %v", r)
	}
	if r.GetShown().GetSflctl().GetMessage() != "PRINTED" {
		t.Fatalf("message %q", r.GetShown().GetSflctl().GetMessage())
	}
	files, err := filepath.Glob(filepath.Join(e.out, "NWINVOICE-1003-*.prt"))
	mustOK(t, err)
	if len(files) != 1 {
		t.Fatalf("spooled files: %v", files)
	}
	body, err := os.ReadFile(files[0])
	mustOK(t, err)
	if !strings.Contains(string(body), "ACME TRADING CO") || !strings.Contains(string(body), "TOTAL DUE") {
		t.Fatalf("invoice text:\n%s", body)
	}
}

func TestOption6PrintsAndSurvivesAFailingPrinter(t *testing.T) {
	for name, o := range map[string]opts{"no directory": {noPrint: true}, "no company area": {noCompny: true}} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, o)
			sc := e.start("").GetShown().GetSflctl()
			pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "6"}), 0)
			mustOK(t, err)
			// NW620C monitors CPF0000: the screen still says PRINTED with nothing printed.
			if pg.GetMessage() != "PRINTED" || len(pg.GetSpooled()) != 0 {
				t.Fatalf("message %q spooled %v", pg.GetMessage(), pg.GetSpooled())
			}
		})
	}
	e := newEnv(t, opts{})
	sc := e.start("").GetShown().GetSflctl()
	pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "6"}), 0)
	mustOK(t, err)
	if len(pg.GetSpooled()) != 1 || pg.GetSpooled()[0].GetRecords() != 11 || pg.GetMessage() != "PRINTED" {
		t.Fatalf("print: %v", pg)
	}
}

func TestValuesRefusalIsInvalidArgumentWithANewState(t *testing.T) {
	e := newEnv(t, opts{})
	sc := e.start("").GetShown().GetSflctl()
	_, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "X"}), 0)
	if code(err) != codes.InvalidArgument || status.Convert(err).Message() != "Value entered for field is not valid." {
		t.Fatalf("refusal: %v", err)
	}
	field, state, ok := screengrpc.StateOf(err)
	if !ok || field != "s1opt" || state == "" {
		t.Fatalf("refusal detail: %q %q %v", field, state, ok)
	}
	// the refused read is the latest read: the program has not run, nothing was written
	if e.status("1001") != "O" {
		t.Fatal("nothing may be written")
	}
	// and the new state is usable
	pg, err := e.page(sc.GetPageToken(), state, nil, 0)
	mustOK(t, err)
	if len(pg.GetRows()) != 12 {
		t.Fatalf("rows %d", len(pg.GetRows()))
	}
}

func TestRequestValidation(t *testing.T) {
	e := newEnv(t, opts{})
	sc := e.start("").GetShown().GetSflctl()
	cases := map[string]func() error{
		"c1cust too long": func() error {
			_, err := e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{C1Cust: "ABCDEF", ScreenState: sc.GetScreenState()})
			return err
		},
		"lda too long": func() error {
			_, err := e.screen.Fmt01(e.ctx(), &pb.Nw610RFmt01Request{Lda: strings.Repeat("A", 1025)})
			return err
		},
		"tampered state": func() error {
			_, err := e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{ScreenState: sc.GetScreenState() + "x"})
			return err
		},
		"missing token": func() error { _, err := e.page("", sc.GetScreenState(), nil, 0); return err },
		"foreign token": func() error { _, err := e.page(sc.GetScreenState(), sc.GetScreenState(), nil, 0); return err },
		"wrong row count": func() error {
			_, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(nil)[:3], 0)
			return err
		},
		"option too long": func() error {
			_, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "45"}), 0)
			return err
		},
		"unknown key": func() error {
			_, err := e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{Key: 9, ScreenState: sc.GetScreenState()})
			return err
		},
		"non-ascii customer": func() error {
			_, err := e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{C1Cust: "A€", ScreenState: sc.GetScreenState()})
			return err
		},
	}
	for name, call := range cases {
		if got := code(call()); got != codes.InvalidArgument {
			t.Errorf("%s: code %v, want InvalidArgument", name, got)
		}
	}
}

func TestLinctlKeyRules(t *testing.T) {
	e := newEnv(t, opts{})
	sc := e.start("").GetShown().GetSflctl()
	pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), opts12(map[int]string{0: "5"}), 0)
	mustOK(t, err)
	l := pg.GetShown().GetLinctl()
	// CF05 exists on SFLCTL only
	_, err = e.screen.Linctl(e.ctx(), &pb.Nw610RLinctlRequest{Key: pb.Nw610RKey_NW610R_KEY_CF05, ScreenState: l.GetScreenState()})
	if code(err) != codes.InvalidArgument {
		t.Fatalf("CF05 on LINCTL: %v", err)
	}
	_, err = e.screen.Linsfl(e.ctx(), &pb.Nw610RLinsflRequest{Key: pb.Nw610RKey_NW610R_KEY_CF05, PageToken: l.GetPageToken(), ScreenState: l.GetScreenState()})
	if code(err) != codes.InvalidArgument {
		t.Fatalf("CF05 on LINSFL: %v", err)
	}
	_, err = e.screen.Linsfl(e.ctx(), &pb.Nw610RLinsflRequest{PageToken: "", ScreenState: l.GetScreenState()})
	if code(err) != codes.InvalidArgument {
		t.Fatalf("no token: %v", err)
	}
	// F3 on LINSFL is Enter on LINCTL: back to the list
	r, err := e.screen.Linsfl(e.ctx(), &pb.Nw610RLinsflRequest{Key: pb.Nw610RKey_NW610R_KEY_CF03, PageToken: l.GetPageToken(), ScreenState: l.GetScreenState()})
	mustOK(t, err)
	if r.GetNext() != "SFLCTL" || r.GetShown().GetSflctl() == nil {
		t.Fatalf("F3: %v", r)
	}
}

func TestEveryEmptyStateIsTheProgramStart(t *testing.T) {
	e := newEnv(t, opts{})
	calls := map[string]func() (string, error){
		"sflctl": func() (string, error) {
			r, err := e.screen.Sflctl(e.ctx(), &pb.Nw610RSflctlRequest{Key: pb.Nw610RKey_NW610R_KEY_CF03, C1Cust: "TOOLONGVALUE"})
			return r.GetNext(), err
		},
		"sflrec": func() (string, error) {
			r, err := e.screen.Sflrec(e.ctx(), &pb.Nw610RSflrecRequest{Key: pb.Nw610RKey_NW610R_KEY_CF03})
			if err == nil && len(r.GetRows()) != 12 {
				return "", status.Error(codes.Unknown, "first page missing")
			}
			return r.GetNext(), err
		},
		"linctl": func() (string, error) {
			r, err := e.screen.Linctl(e.ctx(), &pb.Nw610RLinctlRequest{Key: pb.Nw610RKey_NW610R_KEY_CF12})
			return r.GetShown().GetSflctl().GetNext(), err
		},
		"linsfl": func() (string, error) {
			r, err := e.screen.Linsfl(e.ctx(), &pb.Nw610RLinsflRequest{})
			return r.GetShown().GetSflctl().GetNext(), err
		},
		"dspftr": func() (string, error) {
			r, err := e.screen.Dspftr(e.ctx(), &pb.Nw610RDspftrRequest{})
			return r.GetShown().GetSflctl().GetNext(), err
		},
	}
	for name, call := range calls {
		next, err := call()
		// the key and fields of a first call are not validated or acted on
		if err != nil || next != "SFLCTL" {
			t.Errorf("%s: next=%q err=%v", name, next, err)
		}
	}
}

func TestRollPastTheLastRecordShowsTheLastPage(t *testing.T) {
	e := newEnv(t, opts{})
	sc := e.start("").GetShown().GetSflctl()
	pg, err := e.page(sc.GetPageToken(), sc.GetScreenState(), nil, 0)
	mustOK(t, err)
	pg2, err := e.page(pg.GetNextPageToken(), pg.GetScreenState(), nil, 0)
	mustOK(t, err)
	if pg2.GetMessage() != "" {
		t.Fatalf("message %q", pg2.GetMessage())
	}
	// orders disappear after the load: the token now points past the end
	e.deletePaged()
	pg3, err := e.page(pg.GetNextPageToken(), pg.GetScreenState(), nil, 0)
	mustOK(t, err)
	if !strings.HasPrefix(pg3.GetMessage(), "Roll up or down past the first or last record") || len(pg3.GetRows()) == 0 || !pg3.GetEndOfList() {
		t.Fatalf("roll: %q rows=%d", pg3.GetMessage(), len(pg3.GetRows()))
	}
}

func TestProgramRpcReportsReadiness(t *testing.T) {
	e := newEnv(t, opts{})
	r, err := e.prog.Nw610R(e.ctx(), &pb.Nw610RRequest{})
	mustOK(t, err)
	if r.GetStatus() != "READY" {
		t.Fatalf("status %q", r.GetStatus())
	}
	e = newEnv(t, opts{noStore: true})
	if _, err = e.prog.Nw610R(e.ctx(), &pb.Nw610RRequest{}); code(err) != codes.Unavailable {
		t.Fatalf("no store: %v", err)
	}
	_, err = e.screen.Fmt01(e.ctx(), &pb.Nw610RFmt01Request{})
	if code(err) != codes.Unavailable {
		t.Fatalf("start without a store: %v", err)
	}
}
