package grpchandlers_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"milton_prism/core/services/nw600r"
	"milton_prism/core/services/nw600r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw600r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

type holder struct{ s *db2access.Store }

func (h holder) Do(fn func(*db2access.Store) error) error { return fn(h.s) }

type stack struct {
	screen pb.Nw600RScreenClient
	prog   pb.Nw600RServiceClient
	fake   *db2fake.Fake
	tables repositories.Tables
	store  *db2access.Store
	dir    string
}

func fixedNow() time.Time { return time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC) }

func start(t *testing.T) *stack {
	t.Helper()
	t.Setenv("DB2_HOST", "ibmi.example")
	t.Setenv("DB2_LIBRARY", "NWLIB")
	t.Setenv("DB2_USER", "NWUSER")
	t.Setenv("DB2_PASSWORD", "pw-for-tests")
	t.Setenv("DB2_COMMIT_MODE", "*CS")
	t.Setenv("DB2_CCSID", "273")
	cfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := repositories.NewTables(cfg.Library)
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(tables.All()...)
	fake.ShuffleUnordered(3)
	for _, w := range tables.Written() {
		fake.Journal(w.Qualified(), true)
	}
	if err := fake.DeclareDataArea("NWLEGDTA", "NWNXTORD", 7, 0, "123"); err != nil {
		t.Fatal(err)
	}
	if err := fake.DeclareCharDataArea("NWLEGDTA", "NWCOMP", 40, false, "Northwind Traders"); err != nil {
		t.Fatal(err)
	}
	store, err := db2access.Open(context.Background(), ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, tables.Written()...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	key := []byte(strings.Repeat("k", 32))
	ss, err := screenstate.New(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	lis := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	err = nw600r.Register(server, nw600r.Deps{
		Store: holder{store}, Tables: tables, CommitMode: cfg.CommitMode,
		Libraries: repositories.Libraries{OrderNumber: "NWLEGDTA", Company: "NWLEGDTA"},
		PrintDir:  dir, Clock: svcruntime.NewClock(time.UTC, fixedNow), ScreenState: ss,
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = server.Serve(lis) }()
	t.Cleanup(server.Stop)

	target := struct{ Addr string }{"passthrough:///bufnet"}
	conn, err := grpc.NewClient(target.Addr,
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	s := &stack{screen: pb.NewNw600RScreenClient(conn), prog: pb.NewNw600RServiceClient(conn), fake: fake, tables: tables, store: store, dir: dir}
	s.seed(t)
	return s
}

func (s *stack) insert(t *testing.T, tbl db2access.Table, kv map[string]string) {
	t.Helper()
	var set []db2access.Assign
	for k, v := range kv {
		set = append(set, db2access.Assign{Column: k, Value: v})
	}
	st, err := tbl.Insert(set)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.fake.Seed(st); err != nil {
		t.Fatal(err)
	}
}

func (s *stack) seed(t *testing.T) {
	s.insert(t, s.tables.Cusmst, map[string]string{"CMCUST": "ZZZ", "CMNAME": "Other"})
	s.insert(t, s.tables.Cusmst, map[string]string{"CMCUST": "ACME", "CMNAME": "Acme Corp", "CMADDR": "1 Main St", "CMCITY": "Springfield", "CMPOST": "62701", "CMCNTY": "USA"})
	s.insert(t, s.tables.Empmst, map[string]string{"EMEMP#": "8", "EMFNAM": "Bob", "EMLNAM": "Jones"})
	s.insert(t, s.tables.Empmst, map[string]string{"EMEMP#": "7", "EMFNAM": "Anna", "EMLNAM": "Smith"})
	s.insert(t, s.tables.Codtbl, map[string]string{"CTTYPE": "SHP", "CTCODE": "1", "CTDESC": "Speedy Express"})
	s.insert(t, s.tables.Prdmst, map[string]string{"PMPRD#": "200", "PMNAME": "Gadget", "PMPRIC": "3.33", "PMSTCK": "5"})
	s.insert(t, s.tables.Prdmst, map[string]string{"PMPRD#": "100", "PMNAME": "Widget", "PMPRIC": "10.00", "PMSTCK": "50"})
}

func code(err error) codes.Code { return status.Code(err) }

func hdrReq(state string, key pb.Nw600RKey, cust string) *pb.Nw600RHdrrecRequest {
	return &pb.Nw600RHdrrecRequest{Key: key, H1Cust: cust, H1Emp: 7, H1Odat: 122526, H1Shpv: "1", H1Frt: "5.00", ScreenState: state}
}

func linReq(state string, key pb.Nw600RKey) *pb.Nw600RLinrecRequest {
	return &pb.Nw600RLinrecRequest{Key: key, L0Prt: "N", ScreenState: state}
}

func TestDescribeScreen_ReturnsTheEmbeddedDescriptor(t *testing.T) {
	s := start(t)
	d, err := s.screen.DescribeScreen(context.Background(), &pb.Nw600RDescribeScreenRequest{})
	if err != nil || d.GetProgram() != "NW600R" || d.GetDisplayFile() != "NW600D" || len(d.GetFormats()) != 2 {
		t.Fatalf("%v %v", d, err)
	}
	r, err := s.prog.Nw600R(context.Background(), &pb.Nw600RRequest{})
	if err != nil || r.GetStatus() != "OK" {
		t.Fatalf("%v %v", r, err)
	}
}

func TestFirstCallShowsTheHeaderBeforeReadingAnything(t *testing.T) {
	s := start(t)
	// The first call, on either format's rpc, is the program starting: invalid input is not
	// looked at and the first screen is HDRREC with the new-order fields.
	r, err := s.screen.Hdrrec(context.Background(), &pb.Nw600RHdrrecRequest{H1Emp: -5, H1Cust: "TOOLONGKEY"})
	if err != nil || r.GetNext() != "HDRREC" || r.GetH1Odat() != 122526 || r.GetH1Shpv() != "1" || r.GetScreenState() == "" || r.GetMessage() != "" {
		t.Fatalf("%v %v", r, err)
	}
	l, err := s.screen.Linrec(context.Background(), &pb.Nw600RLinrecRequest{Key: pb.Nw600RKey_NW600R_KEY_CF10})
	if err != nil || l.GetNext() != "HDRREC" || l.GetShown().GetHdrrec().GetH1Odat() != 122526 {
		t.Fatalf("%v %v", l, err)
	}
}

func TestOrderEntryEndToEnd(t *testing.T) {
	s := start(t)
	ctx := context.Background()
	first, _ := s.screen.Hdrrec(ctx, &pb.Nw600RHdrrecRequest{})

	// A wrong customer redisplays the header with the program's message and indicators.
	bad, err := s.screen.Hdrrec(ctx, hdrReq(first.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER, "nope"))
	if err != nil || bad.GetNext() != "HDRREC" || bad.GetMessage() != "CUSTOMER?" || !bad.GetInd_51() || bad.GetH1Cust() != "NOPE" || bad.GetShown() != nil {
		t.Fatalf("%v %v", bad, err)
	}
	// A good one shows LINREC.
	ok, err := s.screen.Hdrrec(ctx, hdrReq(bad.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER, "acme"))
	if err != nil || ok.GetNext() != "LINREC" || ok.GetShown().GetLinrec().GetL0Cust() != "ACME" || ok.GetShown().GetLinrec().GetL0Cnam() != "Acme Corp" ||
		ok.GetShown().GetLinrec().GetL0Frt() != "5.00" || ok.GetH1Enam() != "Anna Smith" || ok.GetH1Shpn() != "Speedy Express" || ok.GetH1Snam() != "Acme Corp" || ok.GetInd_51() {
		t.Fatalf("%v %v", ok, err)
	}
	// Enter on LINREC recalculates.
	lr := linReq(ok.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER)
	lr.Lprd01, lr.Ldsc01, lr.Lprd02, lr.Lprd03, lr.Lqty02 = 100, 15, 200, 999, 3
	calc, err := s.screen.Linrec(ctx, lr)
	if err != nil || calc.GetNext() != "LINREC" || calc.GetMessage() != "CHECK ITEMS" || calc.GetLnam03() != "*NOT FOUND" || !calc.GetInd_63() || calc.GetInd_61() ||
		calc.GetLext01() != "8.50" || calc.GetLext02() != "9.99" || calc.GetLprc02() != "3.33" || calc.GetL0Tot() != "18.49" {
		t.Fatalf("%v %v", calc, err)
	}
	// Enter the order with print: F10 with line 3 fixed.
	lr = linReq(calc.GetScreenState(), pb.Nw600RKey_NW600R_KEY_CF10)
	lr.Lprd01, lr.Ldsc01, lr.Lprd02, lr.Lqty02, lr.L0Prt = 100, 15, 200, 3, "y"
	done, err := s.screen.Linrec(ctx, lr)
	if err != nil {
		t.Fatal(err)
	}
	h := done.GetShown().GetHdrrec()
	if done.GetNext() != "HDRREC" || h.GetH1Msg() != "ORDER 0000123 ENTERED" || h.GetH1Cust() != "" || h.GetH1Odat() != 122526 || h.GetMessage() != "ORDER 0000123 ENTERED" {
		t.Fatalf("%v", done)
	}
	if len(done.GetSpooled()) != 1 || done.GetSpooled()[0].GetSplfname() != "NWINVOICE" || done.GetSpooled()[0].GetProgram() != "NW620R" || done.GetSpooled()[0].GetRecords() != 11 {
		t.Fatalf("spooled %v", done.GetSpooled())
	}
	if _, err := os.Stat(filepath.Join(s.dir, "NWINVOICE-123.prt")); err != nil {
		t.Fatal(err)
	}
	rows, err := s.store.Query(ctx, db2access.Select{Table: s.tables.Orddtl, Where: []db2access.Cond{{Column: "ODORD#", Op: db2access.Eq, Value: "123"}}, OrderBy: []db2access.Order{{Column: "ODLIN#"}}, Limit: 1000})
	if err != nil || len(rows) != 2 {
		t.Fatalf("lines %d %v", len(rows), err)
	}
	if v, _ := s.fake.DataAreaValue("NWLEGDTA", "NWNXTORD"); v != "124" {
		t.Fatalf("data area %s", v)
	}
	// The next order starts from the cleared header.
	next, err := s.screen.Hdrrec(ctx, hdrReq(done.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER, "acme"))
	if err != nil || next.GetNext() != "LINREC" {
		t.Fatalf("%v %v", next, err)
	}
}

func TestPromptsStopAtTheCallAndResume(t *testing.T) {
	s := start(t)
	ctx := context.Background()
	first, _ := s.screen.Hdrrec(ctx, &pb.Nw600RHdrrecRequest{})
	call, err := s.screen.Hdrrec(ctx, hdrReq(first.GetScreenState(), pb.Nw600RKey_NW600R_KEY_CF04, "ac"))
	if err != nil || call.GetNext() != "" || call.GetCall().GetNw190R().GetPkey() != "AC" || call.GetShown() != nil {
		t.Fatalf("%v %v", call, err)
	}
	back, err := s.screen.Resume(ctx, &pb.Nw600RResumeRequest{ScreenState: call.GetScreenState(),
		Returned: &pb.Nw600RCall{Nw190R: &pb.Nw600RCallNw190R{Pkey: "ACME"}}})
	if err != nil || back.GetNext() != "HDRREC" || back.GetShown().GetHdrrec().GetH1Cust() != "ACME" {
		t.Fatalf("%v %v", back, err)
	}
	ok, err := s.screen.Hdrrec(ctx, hdrReq(back.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER, "ACME"))
	if err != nil || ok.GetNext() != "LINREC" {
		t.Fatalf("%v %v", ok, err)
	}
	prompt, err := s.screen.Linrec(ctx, linReq(ok.GetScreenState(), pb.Nw600RKey_NW600R_KEY_CF04))
	if err != nil || prompt.GetCall().GetNw490R() == nil || prompt.GetCall().GetNw490R().GetPkey() != 0 {
		t.Fatalf("%v %v", prompt, err)
	}
	pick, err := s.screen.Resume(ctx, &pb.Nw600RResumeRequest{ScreenState: prompt.GetScreenState(),
		Returned: &pb.Nw600RCall{Nw490R: &pb.Nw600RCallNw490R{Pkey: 200}}})
	if err != nil || pick.GetNext() != "LINREC" || pick.GetShown().GetLinrec().GetLprd01() != 200 || pick.GetShown().GetLinrec().GetLnam01() != "Gadget" {
		t.Fatalf("%v %v", pick, err)
	}
	// Exit ends the program.
	end, err := s.screen.Linrec(ctx, linReq(pick.GetScreenState(), pb.Nw600RKey_NW600R_KEY_CF03))
	if err != nil || end.GetNext() != "return" || end.GetShown() != nil {
		t.Fatalf("%v %v", end, err)
	}
	back2, err := s.screen.Linrec(ctx, linReq(pick.GetScreenState(), pb.Nw600RKey_NW600R_KEY_CF12))
	if err != nil || back2.GetNext() != "HDRREC" || back2.GetShown().GetHdrrec().GetH1Cust() != "ACME" {
		t.Fatalf("%v %v", back2, err)
	}
}

func TestStatusCodesOnTheWire(t *testing.T) {
	s := start(t)
	ctx := context.Background()
	first, _ := s.screen.Hdrrec(ctx, &pb.Nw600RHdrrecRequest{})
	st := first.GetScreenState()

	for name, req := range map[string]*pb.Nw600RHdrrecRequest{
		"negative employee": {H1Emp: -1},
		"customer too long": {H1Cust: "ABCDEF"},
		"freight decimals":  {H1Frt: "1.001"},
		"freight text":      {H1Frt: "abc"},
		"unknown key":       {Key: pb.Nw600RKey(99)},
	} {
		req.ScreenState = st
		if _, err := s.screen.Hdrrec(ctx, req); code(err) != codes.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A state that was not sealed by this service, or was edited.
	if _, err := s.screen.Hdrrec(ctx, &pb.Nw600RHdrrecRequest{ScreenState: "garbage"}); code(err) != codes.InvalidArgument {
		t.Errorf("tampered: %v", err)
	}
	if _, err := s.screen.Hdrrec(ctx, &pb.Nw600RHdrrecRequest{ScreenState: st[:len(st)-3] + "AAA"}); code(err) != codes.InvalidArgument {
		t.Errorf("edited: %v", err)
	}
	// The header's state does not serve LINREC, and Resume needs a call.
	if _, err := s.screen.Linrec(ctx, &pb.Nw600RLinrecRequest{ScreenState: st}); code(err) != codes.InvalidArgument {
		t.Errorf("wrong screen: %v", err)
	}
	if _, err := s.screen.Resume(ctx, &pb.Nw600RResumeRequest{ScreenState: st, Returned: &pb.Nw600RCall{Nw190R: &pb.Nw600RCallNw190R{}}}); code(err) != codes.InvalidArgument {
		t.Errorf("no call: %v", err)
	}
	if _, err := s.screen.Resume(ctx, &pb.Nw600RResumeRequest{}); code(err) != codes.InvalidArgument {
		t.Errorf("empty resume: %v", err)
	}
	if _, err := s.screen.Resume(ctx, &pb.Nw600RResumeRequest{ScreenState: st}); code(err) != codes.InvalidArgument {
		t.Errorf("resume without returned: %v", err)
	}

	// The display station refuses a value outside VALUES with the new sealed state attached.
	ok, _ := s.screen.Hdrrec(ctx, hdrReq(st, pb.Nw600RKey_NW600R_KEY_ENTER, "ACME"))
	bad := linReq(ok.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER)
	bad.L0Prt = "x"
	_, err := s.screen.Linrec(ctx, bad)
	field, state, found := screengrpc.StateOf(err)
	if code(err) != codes.InvalidArgument || !found || field != "l0prt" || state == "" {
		t.Fatalf("refusal: %v %q %v", err, field, found)
	}
	if !strings.Contains(err.Error(), "Value entered for field is not valid.") {
		t.Fatalf("message: %v", err)
	}

	// Store failures: a lock timeout is Aborted, an unreachable database Unavailable.
	s.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, err := s.screen.Hdrrec(ctx, hdrReq(st, pb.Nw600RKey_NW600R_KEY_ENTER, "ACME")); code(err) != codes.Aborted {
		t.Errorf("lock: %v", err)
	}
	s.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "08001", SQLCODE: -30080})
	if _, err := s.screen.Hdrrec(ctx, hdrReq(st, pb.Nw600RKey_NW600R_KEY_ENTER, "ACME")); code(err) != codes.Unavailable {
		t.Errorf("connection: %v", err)
	}
	// A call that outlives its deadline.
	s.fake.SetLatency(300 * time.Millisecond)
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := s.screen.Hdrrec(short, hdrReq(st, pb.Nw600RKey_NW600R_KEY_ENTER, "ACME")); code(err) != codes.DeadlineExceeded {
		t.Errorf("deadline: %v", err)
	}
}

func TestWriteFailuresOnTheWire(t *testing.T) {
	s := start(t)
	ctx := context.Background()
	first, _ := s.screen.Hdrrec(ctx, &pb.Nw600RHdrrecRequest{})
	ok, _ := s.screen.Hdrrec(ctx, hdrReq(first.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER, "ACME"))
	enter := linReq(ok.GetScreenState(), pb.Nw600RKey_NW600R_KEY_CF10)
	enter.Lprd01 = 100

	// The data area is full: FailedPrecondition, nothing written.
	if err := s.fake.DeclareDataArea("NWLEGDTA", "NWNXTORD", 7, 0, "9999999"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.screen.Linrec(ctx, enter); code(err) != codes.FailedPrecondition {
		t.Errorf("full data area: %v", err)
	}
	if err := s.fake.DeclareDataArea("NWLEGDTA", "NWNXTORD", 7, 0, "123"); err != nil {
		t.Fatal(err)
	}
	// An order number already in ORDHDR is a duplicate key: AlreadyExists, and the unit of
	// work is rolled back.
	s.insert(t, s.tables.Ordhdr, map[string]string{"OHORD#": "123", "OHCUST": "OLD"})
	if _, err := s.screen.Linrec(ctx, enter); code(err) != codes.AlreadyExists {
		t.Errorf("duplicate: %v", err)
	}
	if v, _ := s.fake.DataAreaValue("NWLEGDTA", "NWNXTORD"); v != "124" {
		t.Errorf("the consumed number is not given back: %s", v)
	}
	// The euro sign is not in the file's CCSID: InvalidArgument.
	if err := s.fake.DeclareDataArea("NWLEGDTA", "NWNXTORD", 7, 0, "200"); err != nil {
		t.Fatal(err)
	}
	hr := hdrReq(first.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER, "ACME")
	hr.H1Snam = "Price in €"
	if _, err := s.screen.Hdrrec(ctx, hr); code(err) != codes.InvalidArgument {
		t.Errorf("non single-byte text: %v", err)
	}
}

// The sealed state is capped at 16 KiB: a header and ten lines with every field at its
// length must still fit.
func TestSealedStateFitsWithEveryFieldFull(t *testing.T) {
	s := start(t)
	ctx := context.Background()
	long := func(n int, c string) string { return strings.Repeat(c, n) }
	for i := 1; i <= 10; i++ {
		s.insert(t, s.tables.Prdmst, map[string]string{"PMPRD#": "9000" + string(rune('0'+i%10)), "PMNAME": long(40, "N"), "PMPRIC": "99999.99", "PMSTCK": "99999"})
	}
	s.insert(t, s.tables.Cusmst, map[string]string{"CMCUST": "LONG1", "CMNAME": long(40, "C"), "CMADDR": long(60, "A")})
	first, _ := s.screen.Hdrrec(ctx, &pb.Nw600RHdrrecRequest{})
	h := hdrReq(first.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER, "LONG1")
	h.H1Snam, h.H1Sadr, h.H1Scty, h.H1Sreg, h.H1Spst, h.H1Scnt = long(40, "s"), long(60, "s"), long(15, "s"), long(15, "s"), long(10, "s"), long(15, "s")
	h.H1Frt = "99999.99"
	ok, err := s.screen.Hdrrec(ctx, h)
	if err != nil || ok.GetNext() != "LINREC" {
		t.Fatalf("%v %v", ok, err)
	}
	l := linReq(ok.GetScreenState(), pb.Nw600RKey_NW600R_KEY_ENTER)
	l.Lprd01, l.Lprd02, l.Lprd03, l.Lprd04, l.Lprd05 = 90001, 90002, 90003, 90004, 90005
	l.Lprd06, l.Lprd07, l.Lprd08, l.Lprd09, l.Lprd10 = 90006, 90007, 90008, 90009, 90000
	l.Lqty01, l.Lprc01, l.Ldsc01 = 99999, "99999.99", 99
	calc, err := s.screen.Linrec(ctx, l)
	if err != nil || calc.GetNext() != "LINREC" {
		t.Fatalf("%v %v", calc, err)
	}
	if n := len(calc.GetScreenState()); n >= screenstate.MaxEncodedLen {
		t.Fatalf("state of %d characters", n)
	}
}
