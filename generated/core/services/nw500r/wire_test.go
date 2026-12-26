package nw500r_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthgrpc "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	nw500r "milton_prism/core/services/nw500r"
	"milton_prism/core/services/nw500r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw500r/v1"
	"milton_prism/pkg/screenstate"
)

var portCounter atomic.Int32

type rig struct {
	screen pb.Nw500RScreenClient
	prog   pb.Nw500RServiceClient
	conn   *grpc.ClientConn
	ctx    context.Context
	fake   *db2fake.Fake
	table  db2access.Table
}

func b64(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

// token is an Ed25519 JWT the runtime accepts (grant_type access, audience nw500r).
func token(t *testing.T, priv ed25519.PrivateKey) string {
	t.Helper()
	head := b64([]byte(`{"alg":"EdDSA","typ":"JWT"}`))
	body := b64([]byte(fmt.Sprintf(`{"grant_type":"access","aud":"nw500r","sub":"tester","exp":%d}`, time.Now().Unix()+3600)))
	sig := ed25519.Sign(priv, []byte(head+"."+body))
	return head + "." + body + "." + b64(sig)
}

// startRig runs the real runtime server with the real wiring over the Db2 fake.
func startRig(t *testing.T, mode db2access.CommitMode) *rig {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	table, err := repositories.NewTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.ShuffleUnordered(3)
	if mode.Transactional() {
		fake.Journal(table.Qualified(), true)
	}
	dbCfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER", Password: "pw-for-tests", CommitMode: mode, CCSID: 273}
	scr, err := screenstate.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GRPC_HOST", "127.0.0.1")
	t.Setenv("METRICS_HOST", "127.0.0.1")
	t.Setenv("GRPC_ALLOW_PLAINTEXT", "true")
	t.Setenv("GRPC_AUTH_MODE", "token")
	t.Setenv("AUTH_TOKEN_PUBLIC_KEY", hex.EncodeToString(pub))
	t.Setenv("AUTH_TOKEN_AUDIENCE", "nw500r")

	var lastErr error
	for attempt := 0; attempt < 25; attempt++ {
		base := 20000 + (os.Getpid()*7+int(portCounter.Add(1))*2+attempt*101)%30000
		t.Setenv("GRPC_PORT", strconv.Itoa(base))
		t.Setenv("METRICS_PORT", strconv.Itoa(base+1))
		cfg, err := svcruntime.ConfigFromEnv("nw500r", os.Getenv)
		if err != nil {
			t.Fatal(err)
		}
		srv, err := svcruntime.NewServer(cfg)
		if err != nil {
			t.Fatal(err)
		}
		holder := &svcruntime.Holder[*db2access.Store]{}
		holder.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
			return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, dbCfg, table)
		}, time.Millisecond)
		srv.OnShutdownNamed("db2", holder.Close)
		if err := nw500r.Build(srv, nw500r.Deps{Store: holder, Table: table, Mode: mode, Screen: scr}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- srv.Run(ctx) }()

		conn, err := grpc.NewClient(cfg.GRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		probe, stop := context.WithTimeout(context.Background(), 3*time.Second)
		res := make(chan error, 1)
		go func() {
			_, err := healthgrpc.NewHealthClient(conn).Check(probe, &healthgrpc.HealthCheckRequest{}, grpc.WaitForReady(true))
			res <- err
		}()
		select {
		case err = <-done: // the port was taken: try the next one
			lastErr = err
			stop()
			_ = conn.Close()
			cancel()
			continue
		case err = <-res:
			stop()
			if err != nil {
				cancel()
				t.Fatalf("health: %v", err)
			}
		}
		t.Cleanup(func() {
			_ = conn.Close()
			cancel()
			<-done
		})
		for holder.Ready(context.Background()) != nil {
			time.Sleep(time.Millisecond)
		}
		auth := metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+token(t, priv))
		return &rig{screen: pb.NewNw500RScreenClient(conn), prog: pb.NewNw500RServiceClient(conn), conn: conn, ctx: auth, fake: fake, table: table}
	}
	t.Fatalf("the server never started: %v", lastErr)
	return nil
}

func (r *rig) call() (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.ctx, 10*time.Second)
}

func code(err error) codes.Code { return status.Code(err) }

func TestScreenFlowOverGRPC(t *testing.T) {
	for _, mode := range []db2access.CommitMode{db2access.CommitCS, db2access.CommitNone} {
		t.Run(string(mode), func(t *testing.T) { flow(t, startRig(t, mode)) })
	}
}

func flow(t *testing.T, r *rig) {
	ctx, cancel := r.call()
	defer cancel()
	// First call: the program starts and shows its list; the key is not read.
	first, err := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "REG", Key: pb.Nw500RKey_NW500R_KEY_CF12})
	if err != nil {
		t.Fatal(err)
	}
	if first.GetNext() != "SFLCTL" || first.GetC1Titl()[:7] != "Regions" || first.GetC1Type() != "REG" ||
		first.GetMessage() != "No codes on file for this table" || first.GetInd_31() || !first.GetInd_32() || first.GetInd_33() || !first.GetInd_34() {
		t.Fatalf("%v", first)
	}
	// F6: the add screen.
	add, err := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "REG", Key: pb.Nw500RKey_NW500R_KEY_CF06, ScreenState: first.GetScreenState()})
	if err != nil || add.GetNext() != "DTLREC" || add.GetShown().GetDtlrec().GetD1Mode() != "ADD       " || add.GetShown().GetDtlrec().GetInd_40() {
		t.Fatalf("%v %v", add, err)
	}
	d := add.GetShown().GetDtlrec()
	if !d.GetInd_61() || !d.GetInd_62() || d.GetD1Alt1() != "" || d.GetD1L1() != "" {
		t.Fatalf("REG uses no extra field: %v", d)
	}
	// Code required (56), then the add with lower case typed in D1CODE (no LC: upper-cased).
	req, err := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "REG", D1Desc: "x", ScreenState: d.GetScreenState()})
	if err != nil || req.GetNext() != "DTLREC" || !req.GetInd_56() || req.GetMessage() != "Code is required" {
		t.Fatalf("%v %v", req, err)
	}
	added, err := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "REG", D1Code: "n1", D1Desc: "North east", ScreenState: req.GetScreenState()})
	if err != nil || added.GetNext() != "SFLCTL" || added.GetShown().GetSflctl().GetMessage() != "Code added" {
		t.Fatalf("%v %v", added, err)
	}
	ctl := added.GetShown().GetSflctl()
	if !ctl.GetInd_31() {
		t.Fatal("rows to display")
	}
	page, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "REG", PageToken: ctl.GetPageToken(), ScreenState: ctl.GetScreenState()})
	if err != nil || len(page.GetRows()) != 1 || page.GetRows()[0].GetS1Code()[:2] != "N1" || !page.GetEndOfList() ||
		page.GetNextPageToken() != "" || page.GetPageSize() != 13 || page.GetNext() != "SFLCTL" {
		t.Fatalf("%v %v", page, err)
	}
	if len(page.GetRows()[0].GetS1Desc()) != 40 || len(page.GetRows()[0].GetS1Alt()) != 20 {
		t.Fatal("fixed-length fields")
	}
	// A value outside VALUES is refused before the program runs.
	_, err = r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "REG", PageToken: ctl.GetPageToken(), ScreenState: ctl.GetScreenState(),
		Rows: []*pb.Nw500RSflrecRow{{S1Opt: "x"}}})
	if code(err) != codes.InvalidArgument || status.Convert(err).Message() != screenstate.InvalidValueMessage {
		t.Fatalf("VALUES refusal: %v", err)
	}
	// Option 2 (change) shows the detail screen.
	chg, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "REG", PageToken: ctl.GetPageToken(), ScreenState: ctl.GetScreenState(),
		Rows: []*pb.Nw500RSflrecRow{{S1Opt: "2"}}})
	if err != nil || chg.GetNext() != "DTLREC" {
		t.Fatalf("%v %v", chg, err)
	}
	cd := chg.GetShown().GetDtlrec()
	if cd.GetD1Mode() != "CHANGE    " || !cd.GetInd_40() || cd.GetD1Code()[:2] != "N1" || cd.GetD1Desc()[:10] != "North east" {
		t.Fatalf("%v", cd)
	}
	bad, err := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "REG", D1Code: "HACK", D1Desc: "", ScreenState: cd.GetScreenState()})
	if err != nil || bad.GetMessage() != "Description required" || !bad.GetInd_51() || bad.GetD1Code()[:2] != "N1" {
		t.Fatalf("PR field keeps its value: %v %v", bad, err)
	}
	done, err := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "REG", D1Code: "N1", D1Desc: "North", ScreenState: bad.GetScreenState()})
	if err != nil || done.GetNext() != "SFLCTL" || done.GetShown().GetSflctl().GetMessage() != "Code changed" {
		t.Fatalf("%v %v", done, err)
	}
	ctl = done.GetShown().GetSflctl()
	// Option 4 deletes without confirmation.
	del, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "REG", PageToken: ctl.GetPageToken(), ScreenState: ctl.GetScreenState(),
		Rows: []*pb.Nw500RSflrecRow{{S1Opt: "4"}}})
	if err != nil || del.GetNext() != "SFLCTL" || del.GetMessage() != "No codes on file for this table" || len(del.GetRows()) != 0 {
		t.Fatalf("%v %v", del, err)
	}
	// F3 ends the program and returns PTYPE.
	end, err := r.screen.Fmt01(ctx, &pb.Nw500RFmt01Request{Ptype: "REG", Key: pb.Nw500RKey_NW500R_KEY_CF03, ScreenState: del.GetShown().GetSflctl().GetScreenState()})
	if err != nil || end.GetNext() != "return" || end.GetReturnPtype() != "REG" {
		t.Fatalf("%v %v", end, err)
	}
}

func TestPagingAndRowsOverGRPC(t *testing.T) {
	r := startRig(t, db2access.CommitCS)
	ctx, cancel := r.call()
	defer cancel()
	for i := 0; i < 30; i++ { // other types and 30 codes, inserted out of order
		for _, typ := range []string{"DEM", "SHP"} {
			r.seed(t, typ, fmt.Sprintf("C%02d", (i*7)%30), "other")
		}
		r.seed(t, "DEM", fmt.Sprintf("D%02d", (i*7)%30), "demographic")
	}
	first, err := r.screen.Fmt01(ctx, &pb.Nw500RFmt01Request{Ptype: "DEM"})
	if err != nil || first.GetNext() != "SFLCTL" || strings.TrimSpace(first.GetMsglin()) != "" {
		t.Fatalf("%v %v", first, err)
	}
	ctl := first.GetShown().GetSflctl()
	if ctl.GetC1Titl()[:26] != "Customer Demographic Types" {
		t.Fatalf("%q", ctl.GetC1Titl())
	}
	tokenOf, seen := ctl.GetPageToken(), 0
	for p := 0; tokenOf != ""; p++ {
		page, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "DEM", PageToken: tokenOf, ScreenState: ctl.GetScreenState()})
		if err != nil {
			t.Fatal(err)
		}
		want := 13
		if p == 4 {
			want = 60 - 4*13
		}
		if p > 4 || len(page.GetRows()) != want || page.GetEndOfList() != (p == 4) {
			t.Fatalf("page %d: %d rows end=%v", p, len(page.GetRows()), page.GetEndOfList())
		}
		seen += len(page.GetRows())
		tokenOf = page.GetNextPageToken()
	}
	if seen != 60 {
		t.Fatalf("%d rows", seen)
	}
	// A token is for one ptype; another ptype's token or garbage is refused.
	if _, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "SHP", PageToken: ctl.GetPageToken(), ScreenState: ctl.GetScreenState()}); code(err) != codes.InvalidArgument {
		t.Fatalf("%v", err)
	}
	if _, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "DEM", PageToken: "junk", ScreenState: ctl.GetScreenState()}); code(err) != codes.InvalidArgument {
		t.Fatalf("%v", err)
	}
	if _, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "DEM", ScreenState: ctl.GetScreenState()}); code(err) != codes.InvalidArgument {
		t.Fatalf("a page request needs its token: %v", err)
	}
	// More rows than the page holds.
	rows := make([]*pb.Nw500RSflrecRow, 14)
	for i := range rows {
		rows[i] = &pb.Nw500RSflrecRow{}
	}
	if _, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "DEM", PageToken: ctl.GetPageToken(), ScreenState: ctl.GetScreenState(), Rows: rows}); code(err) != codes.InvalidArgument {
		t.Fatalf("%v", err)
	}
	// Two rows with 4 typed on rows 2 and 3 of page 1, then Enter: both deleted, the others stay.
	del, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "DEM", PageToken: ctl.GetPageToken(), ScreenState: ctl.GetScreenState(),
		Rows: []*pb.Nw500RSflrecRow{{}, {S1Opt: "4"}, {S1Opt: "4"}}})
	if err != nil || del.GetMessage() != "Code deleted" || len(del.GetShown().GetSflctl().GetPageToken()) == 0 {
		t.Fatalf("%v %v", del, err)
	}
	total := 0
	tk := del.GetShown().GetSflctl().GetPageToken()
	for tk != "" {
		pg, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "DEM", PageToken: tk, ScreenState: del.GetScreenState()})
		if err != nil {
			t.Fatal(err)
		}
		total += len(pg.GetRows())
		tk = pg.GetNextPageToken()
	}
	if total != 58 {
		t.Fatalf("%d rows left", total)
	}
	// F6 with 4 typed on a row, no Enter, then F12 on the add screen: the row is deleted.
	add, err := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "DEM", PageToken: del.GetShown().GetSflctl().GetPageToken(), ScreenState: del.GetScreenState(),
		Key: pb.Nw500RKey_NW500R_KEY_CF06, Rows: []*pb.Nw500RSflrecRow{{S1Opt: "4"}}})
	if err != nil || add.GetNext() != "DTLREC" {
		t.Fatalf("%v %v", add, err)
	}
	back, err := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "DEM", Key: pb.Nw500RKey_NW500R_KEY_CF12, ScreenState: add.GetShown().GetDtlrec().GetScreenState()})
	if err != nil || back.GetShown().GetSflctl().GetMessage() != "Code deleted" {
		t.Fatalf("%v %v", back, err)
	}
}

func (r *rig) seed(t *testing.T, typ, code, desc string) {
	t.Helper()
	st, err := r.table.Insert([]db2access.Assign{{Column: "CTTYPE", Value: typ}, {Column: "CTCODE", Value: code}, {Column: "CTDESC", Value: desc}})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.fake.Seed(st); err != nil {
		t.Fatal(err)
	}
}

func TestTerritoryScreenOverGRPC(t *testing.T) {
	r := startRig(t, db2access.CommitCS)
	ctx, cancel := r.call()
	defer cancel()
	r.seed(t, "REG", "R1", "Region one")
	first, err := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "TER"})
	if err != nil || first.GetC1Alth()[:6] != "Region" {
		t.Fatalf("%v %v", first, err)
	}
	add, _ := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "TER", Key: pb.Nw500RKey_NW500R_KEY_CF06, ScreenState: first.GetScreenState()})
	d := add.GetShown().GetDtlrec()
	if d.GetInd_61() != true || d.GetInd_62() || d.GetD1L2()[:11] != "Region code" || d.GetD1L1() != "" {
		t.Fatalf("%v", d)
	}
	bad, err := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "TER", D1Code: "t1", D1Desc: "Terr", D1Alt2: "nope", ScreenState: d.GetScreenState()})
	if err != nil || !bad.GetInd_58() || bad.GetMessage() != "Region code not found" {
		t.Fatalf("%v %v", bad, err)
	}
	ok, err := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "TER", D1Code: "t1", D1Desc: "Terr", D1Alt2: "r1", ScreenState: bad.GetScreenState()})
	if err != nil || ok.GetShown().GetSflctl().GetMessage() != "Code added" {
		t.Fatalf("no LC check on ALT2: upper-cased to R1: %v %v", ok, err)
	}
}

func TestErrorsOverGRPC(t *testing.T) {
	r := startRig(t, db2access.CommitCS)
	ctx, cancel := r.call()
	defer cancel()
	first, err := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "SHP"})
	if err != nil {
		t.Fatal(err)
	}
	st := first.GetScreenState()
	cases := []struct {
		name string
		call func() error
		want codes.Code
	}{
		{"ptype too long", func() error { _, e := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "SHPX"}); return e }, codes.InvalidArgument},
		{"tampered state", func() error {
			_, e := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "SHP", ScreenState: st + "x"})
			return e
		}, codes.InvalidArgument},
		{"state of another ptype", func() error {
			_, e := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "REG", ScreenState: st})
			return e
		}, codes.InvalidArgument},
		{"detail call on the list screen", func() error {
			_, e := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "SHP", ScreenState: st})
			return e
		}, codes.FailedPrecondition},
		{"field too long", func() error {
			add, _ := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "SHP", Key: pb.Nw500RKey_NW500R_KEY_CF06, ScreenState: st})
			_, e := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "SHP", D1Code: "ABCDEFGHIJK", ScreenState: add.GetShown().GetDtlrec().GetScreenState()})
			return e
		}, codes.InvalidArgument},
		{"CF06 is not a key of the detail record", func() error {
			add, _ := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "SHP", Key: pb.Nw500RKey_NW500R_KEY_CF06, ScreenState: st})
			_, e := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "SHP", Key: pb.Nw500RKey_NW500R_KEY_CF06, ScreenState: add.GetShown().GetDtlrec().GetScreenState()})
			return e
		}, codes.InvalidArgument},
		{"list call on the detail screen", func() error {
			add, _ := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "SHP", Key: pb.Nw500RKey_NW500R_KEY_CF06, ScreenState: st})
			_, e := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "SHP", ScreenState: add.GetShown().GetDtlrec().GetScreenState()})
			return e
		}, codes.FailedPrecondition},
		{"s1opt too long", func() error {
			_, e := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "SHP", PageToken: first.GetPageToken(), ScreenState: st, Rows: []*pb.Nw500RSflrecRow{{S1Opt: "22"}}})
			return e
		}, codes.InvalidArgument},
		{"program call ptype too long", func() error { _, e := r.prog.Nw500R(ctx, &pb.Nw500RRequest{Ptype: "ABCD"}); return e }, codes.InvalidArgument},
		{"no token", func() error {
			_, e := r.screen.Sflctl(context.Background(), &pb.Nw500RSflctlRequest{Ptype: "SHP"})
			return e
		}, codes.Unauthenticated},
		{"unrepresentable character", func() error {
			add, _ := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "SHP", Key: pb.Nw500RKey_NW500R_KEY_CF06, ScreenState: st})
			_, e := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "SHP", D1Code: "EUR", D1Desc: "price in €", ScreenState: add.GetShown().GetDtlrec().GetScreenState()})
			return e
		}, codes.InvalidArgument},
		{"store failure is Unavailable without the cause", func() error {
			r.fake.FailQuery(r.table.Qualified(), db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
			_, e := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "REG"})
			return e
		}, codes.Unavailable},
	}
	for _, c := range cases {
		if got := code(c.call()); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestProgramAndDescribeOverGRPC(t *testing.T) {
	r := startRig(t, db2access.CommitNone)
	ctx, cancel := r.call()
	defer cancel()
	out, err := r.prog.Nw500R(ctx, &pb.Nw500RRequest{Ptype: "CAT"})
	if err != nil || out.GetStatus() != "OK" || out.GetPtype() != "CAT" {
		t.Fatalf("%v %v", out, err)
	}
	d, err := r.screen.DescribeScreen(ctx, &pb.Nw500RDescribeScreenRequest{})
	if err != nil || d.GetProgram() != "NW500R" || len(d.GetFormats()) != 4 {
		t.Fatalf("%v %v", d, err)
	}
	raw, err := os.ReadFile("screens/nw500r.descriptor.json")
	if err != nil || len(raw) == 0 {
		t.Fatal(err)
	}
	// Every call of the screen service starts the program when its state is empty.
	for _, f := range []func() (string, error){
		func() (string, error) {
			o, e := r.screen.Fmt01(ctx, &pb.Nw500RFmt01Request{Ptype: "CAT"})
			return o.GetNext(), e
		},
		func() (string, error) {
			o, e := r.screen.Sflctl(ctx, &pb.Nw500RSflctlRequest{Ptype: "CAT"})
			return o.GetNext(), e
		},
		func() (string, error) {
			o, e := r.screen.Sflrec(ctx, &pb.Nw500RSflrecRequest{Ptype: "CAT"})
			return o.GetNext(), e
		},
		func() (string, error) {
			o, e := r.screen.Dtlrec(ctx, &pb.Nw500RDtlrecRequest{Ptype: "CAT"})
			return o.GetNext(), e
		},
	} {
		if next, err := f(); err != nil || next != "SFLCTL" {
			t.Fatalf("%q %v", next, err)
		}
	}
}
