package nw200r_test

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw200r/v1"
	"milton_prism/pkg/screenstate/screengrpc"
)

type wire struct {
	e      *env
	screen pb.Nw200RScreenClient
	prog   pb.Nw200RServiceClient
}

type dialConfig struct{ Addr string }

func newWire(t *testing.T) *wire {
	t.Helper()
	e := newEnv(t, db2access.CommitCS)
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	pb.RegisterNw200RScreenServer(srv, e.h)
	pb.RegisterNw200RServiceServer(srv, e.h)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	cfg := dialConfig{Addr: "passthrough:///bufnet"}
	conn, err := grpc.NewClient(cfg.Addr,
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &wire{e: e, screen: pb.NewNw200RScreenClient(conn), prog: pb.NewNw200RServiceClient(conn)}
}

func code(err error) codes.Code { return status.Code(err) }

func wantCode(t *testing.T, what string, err error, want codes.Code) {
	t.Helper()
	if code(err) != want {
		t.Fatalf("%s: code %v (%v), want %v", what, code(err), err, want)
	}
}

func TestWire_ProgramAndDescriptor(t *testing.T) {
	w := newWire(t)
	r, err := w.prog.Nw200R(ctx, &pb.Nw200RRequest{})
	if err != nil || r.GetStatus() != "INTERACTIVE" {
		t.Fatalf("%v %v", r, err)
	}
	d, err := w.screen.DescribeScreen(ctx, &pb.Nw200RDescribeScreenRequest{})
	if err != nil || d.GetProgram() != "NW200R" || d.GetDisplayFile() != "NW200D" || len(d.GetFormats()) != 6 {
		t.Fatalf("%v %v", d, err)
	}
}

func TestWire_Fmt01(t *testing.T) {
	w := newWire(t)
	w.e.seed(emp{no: "1", lnam: "A", fnam: "A"})
	r, err := w.screen.Fmt01(ctx, &pb.Nw200RFmt01Request{})
	if err != nil || r.GetNext() != "SFLCTL" || r.GetShown().GetSflctl().GetPageToken() == "" || r.GetStatus() != "OK" {
		t.Fatalf("%v %v", r, err)
	}
	_, err = w.screen.Fmt01(ctx, &pb.Nw200RFmt01Request{ScreenState: r.GetScreenState()})
	wantCode(t, "fmt01 with state", err, codes.FailedPrecondition)
	_, err = w.screen.Fmt01(ctx, &pb.Nw200RFmt01Request{ScreenState: "junk"})
	wantCode(t, "fmt01 tampered", err, codes.InvalidArgument)
}

func TestWire_SflctlStatusCodes(t *testing.T) {
	w := newWire(t)
	w.e.seed(emp{no: "1", lnam: "A", fnam: "A"}, emp{no: "2", lnam: "B", fnam: "B"})
	r, err := w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{})
	if err != nil || r.GetNext() != "SFLCTL" || !r.GetInd_31() || !r.GetInd_32() || r.GetInd_33() || !r.GetInd_34() || r.GetPageToken() == "" {
		t.Fatalf("%v %v", r, err)
	}
	r2, err := w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{Key: pb.Nw200RKey_NW200R_KEY_ROLLUP, ScreenState: r.GetScreenState()})
	if err != nil || r2.GetMessage() != "No more records" {
		t.Fatalf("%v %v", r2, err)
	}
	r3, err := w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{Key: pb.Nw200RKey_NW200R_KEY_ENTER, C1Pos: "b", ScreenState: r.GetScreenState()})
	if err != nil || r3.GetC1Pos() != "B" {
		t.Fatalf("%v %v", r3, err)
	}
	_, err = w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{ScreenState: "junk"})
	wantCode(t, "tampered", err, codes.InvalidArgument)
	_, err = w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{C1Pos: "123456789012345678901", ScreenState: r.GetScreenState()})
	wantCode(t, "long c1pos", err, codes.InvalidArgument)
	w.e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	_, err = w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{})
	wantCode(t, "store down", err, codes.Unavailable)
	w.e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err = w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{})
	wantCode(t, "lock timeout", err, codes.Aborted)
	w.e.fake.FailQuery("NWLIB.EMPMST", nil)
	end, err := w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{Key: pb.Nw200RKey_NW200R_KEY_CF03, ScreenState: r.GetScreenState()})
	if err != nil || end.GetNext() != "return" || end.GetScreenState() != "" {
		t.Fatalf("%v %v", end, err)
	}
}

func TestWire_TimeoutIsDeadlineExceeded(t *testing.T) {
	w := newWire(t)
	w.e.seed(emp{no: "1", lnam: "A", fnam: "A"})
	w.e.fake.SetLatency(500 * time.Millisecond)
	c, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	_, err := w.screen.Sflctl(c, &pb.Nw200RSflctlRequest{})
	if code(err) != codes.DeadlineExceeded {
		t.Fatalf("%v", err)
	}
	w.e.fake.SetLatency(0)
}

func TestWire_SflrecPageRefusalAndOptions(t *testing.T) {
	w := newWire(t)
	w.e.seed(emp{no: "1", lnam: "A", fnam: "A"}, emp{no: "2", lnam: "B", fnam: "B"})
	c, err := w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{})
	if err != nil {
		t.Fatal(err)
	}
	page, err := w.screen.Sflrec(ctx, &pb.Nw200RSflrecRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState()})
	if err != nil || len(page.GetRows()) != 2 || page.GetPageSize() != 12 || page.GetNext() != "SFLCTL" || !page.GetEndOfList() ||
		page.GetNextPageToken() != "" || page.GetRows()[1].GetS1Emp() != 2 || page.GetRows()[0].GetS1Lnam() != "A" {
		t.Fatalf("%v %v", page, err)
	}
	_, err = w.screen.Sflrec(ctx, &pb.Nw200RSflrecRequest{PageToken: "junk", ScreenState: c.GetScreenState()})
	wantCode(t, "bad token", err, codes.InvalidArgument)
	_, err = w.screen.Sflrec(ctx, &pb.Nw200RSflrecRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*pb.Nw200RSflrecRow{{S1Opt: "8"}}})
	wantCode(t, "values refusal", err, codes.InvalidArgument)
	if f, st, ok := screengrpc.StateOf(err); !ok || f != "s1opt" || st == "" {
		t.Fatalf("refusal detail: %q %q %v", f, st, ok)
	}
	_, err = w.screen.Sflrec(ctx, &pb.Nw200RSflrecRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*pb.Nw200RSflrecRow{{}, {}, {}}})
	wantCode(t, "too many rows", err, codes.InvalidArgument)
	act, err := w.screen.Sflrec(ctx, &pb.Nw200RSflrecRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*pb.Nw200RSflrecRow{{S1Opt: "2"}}})
	if err != nil || act.GetNext() != "DTLREC" || act.GetShown().GetDtlrec().GetD1Emp() != 1 || act.GetShown().GetDtlrec().GetD1Mode() != "CHANGE" ||
		!act.GetShown().GetDtlrec().GetInd_40() {
		t.Fatalf("%v %v", act, err)
	}
	w.e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	_, err = w.screen.Sflrec(ctx, &pb.Nw200RSflrecRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*pb.Nw200RSflrecRow{{S1Opt: "2"}}})
	wantCode(t, "chain failure", err, codes.Unavailable)
	w.e.fake.FailQuery("NWLIB.EMPMST", nil)
	start, err := w.screen.Sflrec(ctx, &pb.Nw200RSflrecRequest{})
	if err != nil || start.GetShown().GetSflctl().GetPageToken() == "" {
		t.Fatalf("%v %v", start, err)
	}
}

func TestWire_DetailScreens(t *testing.T) {
	w := newWire(t)
	w.e.seed(emp{no: "1", lnam: "A", fnam: "A"})
	c, err := w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{Key: pb.Nw200RKey_NW200R_KEY_ENTER})
	if err != nil {
		t.Fatal(err)
	}
	add, err := w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{Key: pb.Nw200RKey_NW200R_KEY_CF06, ScreenState: c.GetScreenState()})
	if err != nil || add.GetNext() != "DTLREC" || add.GetShown().GetDtlrec().GetD1Emp() != 2 {
		t.Fatalf("%v %v", add, err)
	}
	st := add.GetScreenState()
	_, err = w.screen.Dltrec(ctx, &pb.Nw200RDltrecRequest{ScreenState: st})
	wantCode(t, "dltrec at dtlrec", err, codes.FailedPrecondition)
	_, err = w.screen.Notrec(ctx, &pb.Nw200RNotrecRequest{ScreenState: st})
	wantCode(t, "notrec at dtlrec", err, codes.FailedPrecondition)
	_, err = w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{ScreenState: st})
	wantCode(t, "sflctl at dtlrec", err, codes.FailedPrecondition)
	_, err = w.screen.Dtlrec(ctx, &pb.Nw200RDtlrecRequest{D1Emp: 100000, ScreenState: st})
	wantCode(t, "emp range", err, codes.InvalidArgument)
	_, err = w.screen.Dtlrec(ctx, &pb.Nw200RDtlrecRequest{D1Emp: 2, D1Lnam: "Euro€", D1Fnam: "F", ScreenState: st})
	wantCode(t, "not representable", err, codes.InvalidArgument)
	_, err = w.screen.Dtlrec(ctx, &pb.Nw200RDtlrecRequest{Key: pb.Nw200RKey_NW200R_KEY_ROLLUP, ScreenState: st})
	wantCode(t, "key", err, codes.InvalidArgument)
	_, err = w.screen.Dtlrec(ctx, &pb.Nw200RDtlrecRequest{ScreenState: "junk"})
	wantCode(t, "tampered", err, codes.InvalidArgument)
	bad, err := w.screen.Dtlrec(ctx, &pb.Nw200RDtlrecRequest{D1Emp: 2, ScreenState: st})
	if err != nil || bad.GetNext() != "DTLREC" || bad.GetD1Msg() != "Name is required" || !bad.GetInd_52() || bad.GetMessage() != "Name is required" {
		t.Fatalf("%v %v", bad, err)
	}
	done, err := w.screen.Dtlrec(ctx, &pb.Nw200RDtlrecRequest{D1Emp: 2, D1Lnam: "New", D1Fnam: "Guy", D1Bdat: 12081948, ScreenState: bad.GetScreenState()})
	if err != nil || done.GetNext() != "SFLCTL" || done.GetShown().GetSflctl().GetMessage() != "Employee added" || done.GetMessage() != "Employee added" {
		t.Fatalf("%v %v", done, err)
	}

	// Delete: refusal then confirm.
	dlt, err := w.screen.Sflrec(ctx, &pb.Nw200RSflrecRequest{ScreenState: done.GetShown().GetSflctl().GetScreenState(),
		PageToken: done.GetShown().GetSflctl().GetPageToken(), Rows: []*pb.Nw200RSflrecRow{{}, {S1Opt: "4"}}})
	if err != nil || dlt.GetShown().GetDltrec().GetD2Emp() != 2 || dlt.GetShown().GetDltrec().GetD2Name() != "New" || dlt.GetShown().GetDltrec().GetD2Conf() != "N" {
		t.Fatalf("%v %v", dlt, err)
	}
	dst := dlt.GetShown().GetDltrec().GetScreenState()
	_, err = w.screen.Dltrec(ctx, &pb.Nw200RDltrecRequest{D2Conf: "Q", ScreenState: dst})
	wantCode(t, "dltrec values", err, codes.InvalidArgument)
	_, err = w.screen.Dltrec(ctx, &pb.Nw200RDltrecRequest{Key: pb.Nw200RKey_NW200R_KEY_CF06, D2Conf: "Y", ScreenState: dst})
	wantCode(t, "dltrec key", err, codes.InvalidArgument)
	_, err = w.screen.Dtlrec(ctx, &pb.Nw200RDtlrecRequest{ScreenState: dst})
	wantCode(t, "dtlrec at dltrec", err, codes.FailedPrecondition)
	w.e.fake.FailExec(db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	_, err = w.screen.Dltrec(ctx, &pb.Nw200RDltrecRequest{D2Conf: "Y", ScreenState: dst})
	w.e.fake.FailExec(nil)
	wantCode(t, "delete failure", err, codes.Unavailable)
	gone, err := w.screen.Dltrec(ctx, &pb.Nw200RDltrecRequest{D2Conf: "Y", ScreenState: dst})
	if err != nil || gone.GetNext() != "SFLCTL" || gone.GetShown().GetSflctl().GetMessage() != "Employee deleted" {
		t.Fatalf("%v %v", gone, err)
	}
}

func TestWire_NotesAndResume(t *testing.T) {
	w := newWire(t)
	w.e.seed(emp{no: "1", lnam: "Miller", fnam: "A"})
	w.e.seedNote("1", 10, "hello")
	c, err := w.screen.Sflctl(ctx, &pb.Nw200RSflctlRequest{})
	if err != nil {
		t.Fatal(err)
	}
	rows := func(opt string) *pb.Nw200RSflrecRequest {
		return &pb.Nw200RSflrecRequest{ScreenState: c.GetScreenState(), PageToken: c.GetPageToken(), Rows: []*pb.Nw200RSflrecRow{{S1Opt: opt}}}
	}
	n, err := w.screen.Sflrec(ctx, rows("7"))
	if err != nil || n.GetShown().GetNotrec().GetN01() != "hello" || n.GetShown().GetNotrec().GetN0Name() != "Miller" || n.GetShown().GetNotrec().GetN0Emp() != 1 {
		t.Fatalf("%v %v", n, err)
	}
	nst := n.GetShown().GetNotrec().GetScreenState()
	long := make([]byte, 61)
	for i := range long {
		long[i] = 'x'
	}
	_, err = w.screen.Notrec(ctx, &pb.Nw200RNotrecRequest{N03: string(long), ScreenState: nst})
	wantCode(t, "long note", err, codes.InvalidArgument)
	_, err = w.screen.Notrec(ctx, &pb.Nw200RNotrecRequest{ScreenState: "junk"})
	wantCode(t, "tampered", err, codes.InvalidArgument)
	_, err = w.screen.Dltrec(ctx, &pb.Nw200RDltrecRequest{ScreenState: nst})
	wantCode(t, "dltrec at notrec", err, codes.FailedPrecondition)
	saved, err := w.screen.Notrec(ctx, &pb.Nw200RNotrecRequest{N01: "hello", N02: "World", ScreenState: nst})
	if err != nil || saved.GetNext() != "SFLCTL" || saved.GetMessage() != "Notes saved" {
		t.Fatalf("%v %v", saved, err)
	}

	call, err := w.screen.Sflrec(ctx, rows("9"))
	if err != nil || call.GetCall().GetNw510R().GetPemp() != 1 || call.GetNext() != "" || call.GetShown() != nil {
		t.Fatalf("%v %v", call, err)
	}
	_, err = w.screen.Resume(ctx, &pb.Nw200RResumeRequest{ScreenState: call.GetScreenState()})
	wantCode(t, "resume without returned", err, codes.InvalidArgument)
	_, err = w.screen.Resume(ctx, &pb.Nw200RResumeRequest{Returned: &pb.Nw200RCall{Nw510R: &pb.Nw200RCallNw510R{Pemp: 1}}})
	wantCode(t, "resume without state", err, codes.InvalidArgument)
	_, err = w.screen.Resume(ctx, &pb.Nw200RResumeRequest{ScreenState: c.GetScreenState(), Returned: &pb.Nw200RCall{Nw510R: &pb.Nw200RCallNw510R{Pemp: 1}}})
	wantCode(t, "resume outside a call", err, codes.FailedPrecondition)
	back, err := w.screen.Resume(ctx, &pb.Nw200RResumeRequest{ScreenState: call.GetScreenState(), Returned: &pb.Nw200RCall{Nw510R: &pb.Nw200RCallNw510R{Pemp: 1}}})
	if err != nil || back.GetNext() != "SFLCTL" || len(back.GetShown().GetSflctl().GetPageToken()) == 0 {
		t.Fatalf("%v %v", back, err)
	}
}
