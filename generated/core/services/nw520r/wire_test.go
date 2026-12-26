package nw520r_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthgrpc "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	nw520r "milton_prism/core/services/nw520r"
	"milton_prism/core/services/nw520r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	nw520rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw520r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

type harness struct {
	t      *testing.T
	fake   *db2fake.Fake
	tables repositories.Tables
	verify *repositories.Db2 // a second view of the same store, to check what was written
	screen nw520rv1.Nw520RScreenClient
	prog   nw520rv1.Nw520RServiceClient
	conn   *grpc.ClientConn
	token  string
}

func freeAddr(t *testing.T) (string, string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	h, p, _ := net.SplitHostPort(l.Addr().String())
	return h, p
}

func newHarness(t *testing.T, mode string) *harness {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	host, port := freeAddr(t)
	_, mport := freeAddr(t)
	for k, v := range map[string]string{
		"GRPC_HOST": host, "GRPC_PORT": port, "METRICS_HOST": host, "METRICS_PORT": mport,
		"GRPC_ALLOW_PLAINTEXT": "true", "GRPC_AUTH_MODE": "token",
		"AUTH_TOKEN_PUBLIC_KEY": hex.EncodeToString(pub), "AUTH_TOKEN_AUDIENCE": "nw520r",
		"DB2_HOST": "ibmi.example", "DB2_LIBRARY": "NWLIB", "DB2_USER": "NWUSER",
		"DB2_PASSWORD": "pw-for-tests", "DB2_COMMIT_MODE": mode, "DB2_CCSID": "37",
	} {
		t.Setenv(k, v)
	}
	cfg, err := svcruntime.ConfigFromEnv("nw520r", os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	screenCfg, err := screenstate.New(bytes.Repeat([]byte("k"), 32))
	if err != nil {
		t.Fatal(err)
	}
	tables, err := repositories.NewTables(dbCfg.Library)
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.ShuffleUnordered(3)
	fake.Declare(tables.Codtbl, tables.Cusdem, tables.Cusmst)
	fake.Journal(tables.Cusdem.Qualified(), true)

	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	holder := &svcruntime.Holder[*db2access.Store]{}
	srv.OnShutdownNamed("db2", holder.Close)
	if err := nw520r.Build(srv, holder, tables, dbCfg.CommitMode, screenCfg); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	holder.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, dbCfg, tables.Written()...)
	}, 10*time.Millisecond)
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Run did not return")
		}
	})

	tok, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{
		"grant_type": "access", "aud": "nw520r", "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.NewClient(cfg.GRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	h := &harness{t: t, fake: fake, tables: tables, conn: conn, token: tok,
		verify: repositories.NewDb2(holder, tables, dbCfg.CommitMode),
		screen: nw520rv1.NewNw520RScreenClient(conn), prog: nw520rv1.NewNw520RServiceClient(conn)}
	// The service is ready when /readyz's check, a ping of the store, passes: the gRPC
	// health status follows it.
	hc := healthgrpc.NewHealthClient(conn)
	deadline := time.Now().Add(10 * time.Second)
	for {
		r, err := hc.Check(context.Background(), &healthgrpc.HealthCheckRequest{})
		if err == nil && r.GetStatus() == healthgrpc.HealthCheckResponse_SERVING {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the service never became ready: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.seedDefault()
	return h
}

func (h *harness) seed(tb db2access.Table, kv ...string) {
	h.t.Helper()
	var set []db2access.Assign
	for i := 0; i < len(kv); i += 2 {
		set = append(set, db2access.Assign{Column: kv[i], Value: kv[i+1]})
	}
	st, err := tb.Insert(set)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := h.fake.Seed(st); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) seedDefault() {
	for _, r := range [][]string{{"C0002", "OTHER CO"}, {"C0001", "ACME CORP"}} {
		h.seed(h.tables.Cusmst, "CMCUST", r[0], "CMNAME", r[1])
	}
	for _, r := range [][]string{{"DEM", "SILVER", "Silver customer"}, {"REG", "GOLD", "A region"}, {"DEM", "GOLD", "Gold customer"}, {"DEM", "PLAT", "Platinum"}} {
		h.seed(h.tables.Codtbl, "CTTYPE", r[0], "CTCODE", r[1], "CTDESC", r[2])
	}
	for _, r := range [][]string{{"C0001", "SILVER"}, {"C0002", "PLAT"}, {"C0001", "OLDTYPE"}, {"C0001", "GOLD"}} {
		h.seed(h.tables.Cusdem, "CDCUST", r[0], "CDTYPE", r[1])
	}
	for i := 1; i <= 13; i++ {
		h.seed(h.tables.Cusdem, "CDCUST", "C0003", "CDTYPE", "T"+strconv.Itoa(100+i))
	}
}

func (h *harness) ctx() context.Context {
	return metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+h.token)
}

func code(err error) codes.Code { return status.Code(err) }

func (h *harness) start(pcust string) *nw520rv1.Nw520RSflctlResponse {
	h.t.Helper()
	r, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: pcust})
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func (h *harness) page(pcust, state, token string) *nw520rv1.Nw520RSflrecResponse {
	h.t.Helper()
	r, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: pcust, ScreenState: state, PageToken: token})
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func trim(s string) string { return strings.TrimRight(s, " ") }

func codesOf(rows []*nw520rv1.Nw520RSflrecRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, trim(r.GetS1Code()))
	}
	return out
}

func TestWire_FirstScreenAndPage(t *testing.T) {
	h := newHarness(t, "*CS")
	r := h.start("C0001")
	if r.GetNext() != "SFLCTL" || r.GetH1Key() != "C0001" || trim(r.GetH1Name()) != "ACME CORP" || len(r.GetH1Name()) != 40 {
		t.Fatalf("%+v", r)
	}
	if !r.GetInd_31() || !r.GetInd_32() || r.GetInd_33() || !r.GetInd_34() || r.GetPageToken() == "" || r.GetScreenState() == "" {
		t.Fatalf("%+v", r)
	}
	p := h.page("C0001", r.GetScreenState(), r.GetPageToken())
	if p.GetNext() != "SFLCTL" || p.GetPageSize() != 12 || !p.GetEndOfList() || p.GetNextPageToken() != "" || p.GetScreenState() != r.GetScreenState() {
		t.Fatalf("%+v", p)
	}
	// GOLD, OLDTYPE, SILVER: the other customer's PLAT is not here, and the REG code GOLD
	// does not give the DEM description.
	if got := strings.Join(codesOf(p.GetRows()), ","); got != "GOLD,OLDTYPE,SILVER" {
		t.Fatalf("rows %s", got)
	}
	d := []string{trim(p.Rows[0].S1Desc), trim(p.Rows[1].S1Desc), trim(p.Rows[2].S1Desc)}
	if d[0] != "Gold customer" || d[1] != "*NOT ON FILEr" || d[2] != "Silver customer" {
		t.Fatalf("descriptions %q", d)
	}
	for _, row := range p.Rows {
		if len(row.S1Opt) != 1 || len(row.S1Code) != 10 || len(row.S1Desc) != 50 {
			t.Fatalf("row lengths %+v", row)
		}
	}
	// Without a token the first page is shown.
	if q := h.page("C0001", r.GetScreenState(), ""); len(q.Rows) != 3 {
		t.Fatalf("%+v", q)
	}
}

func TestWire_CustomerNotOnFileAndEmptySubfile(t *testing.T) {
	h := newHarness(t, "*NONE")
	r := h.start("C9999")
	if trim(r.GetH1Name()) != "Employee not on file" || r.GetInd_31() || r.GetMessage() != "No territories assigned" {
		t.Fatalf("%+v", r)
	}
	if p := h.page("C9999", r.GetScreenState(), r.GetPageToken()); len(p.Rows) != 0 || !p.EndOfList {
		t.Fatalf("%+v", p)
	}
}

func TestWire_PagingAndRollPastTheEnd(t *testing.T) {
	h := newHarness(t, "*CS")
	r := h.start("C0003")
	p1 := h.page("C0003", r.GetScreenState(), r.GetPageToken())
	if len(p1.Rows) != 12 || p1.EndOfList || p1.NextPageToken == "" {
		t.Fatalf("%+v", p1)
	}
	p2 := h.page("C0003", r.GetScreenState(), p1.NextPageToken)
	if len(p2.Rows) != 1 || !p2.EndOfList || p2.NextPageToken != "" || trim(p2.Rows[0].S1Code) != "T113" {
		t.Fatalf("%+v", p2)
	}
	// Another job removes the last row; the same token now points past the end.
	if ok, err := h.verify.Remove(context.Background(), "C0003", "T113"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	p3 := h.page("C0003", r.GetScreenState(), p1.NextPageToken)
	if len(p3.Rows) != 12 || !p3.EndOfList || !strings.HasPrefix(p3.Message, "Roll up or down past the first or last record") {
		t.Fatalf("%+v", p3)
	}
}

func TestWire_AddDialog(t *testing.T) {
	for _, mode := range []string{"*CS", "*NONE"} {
		h := newHarness(t, mode)
		r := h.start("C0001")
		a, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001", ScreenState: r.ScreenState, Key: nw520rv1.Nw520RKey_NW520R_KEY_CF06})
		if err != nil || a.GetNext() != "ADDREC" || a.GetShown().GetAddrec() == nil {
			t.Fatalf("%v %+v", err, a)
		}
		ad := a.GetShown().GetAddrec()
		if ad.GetA1Code() != strings.Repeat(" ", 10) || ad.GetInd_51() || ad.GetInd_52() || ad.GetMessage() != "" {
			t.Fatalf("%+v", ad)
		}
		press := func(state, c string) (*nw520rv1.Nw520RAddrecResponse, error) {
			return h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: state, A1Code: c})
		}
		nf, err := press(ad.ScreenState, "nope")
		if err != nil || nf.Next != "ADDREC" || !nf.Ind_51 || nf.Ind_52 || nf.Message != "Code not found" || trim(nf.A1Code) != "NOPE" {
			t.Fatalf("%v %+v", err, nf)
		}
		as, err := press(nf.ScreenState, "silver")
		if err != nil || !as.Ind_52 || as.Ind_51 || as.Message != "Already assigned" {
			t.Fatalf("%v %+v", err, as)
		}
		ok, err := press(as.ScreenState, "plat")
		if err != nil || ok.Next != "SFLCTL" || ok.Message != "Type added" {
			t.Fatalf("%v %+v", err, ok)
		}
		sh := ok.GetShown().GetSflctl()
		if sh == nil || sh.Message != "Type added" || !sh.Ind_31 || sh.PageToken == "" || trim(sh.H1Name) != "ACME CORP" {
			t.Fatalf("%+v", sh)
		}
		if has, err := h.verify.Exists(context.Background(), "C0001", "PLAT"); !has || err != nil {
			t.Fatalf("%s: PLAT was not written: %v %v", mode, has, err)
		}
		pg := h.page("C0001", sh.ScreenState, sh.PageToken)
		if got := strings.Join(codesOf(pg.Rows), ","); got != "GOLD,OLDTYPE,PLAT,SILVER" {
			t.Fatalf("%s: rows %s", mode, got)
		}
		// F12 leaves the dialog for the list, it does not end the program.
		a, _ = h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001", ScreenState: sh.ScreenState, Key: nw520rv1.Nw520RKey_NW520R_KEY_CF06})
		back, err := h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: a.ScreenState, Key: nw520rv1.Nw520RKey_NW520R_KEY_CF12})
		if err != nil || back.Next != "SFLCTL" || back.Shown.GetSflctl() == nil || back.Message != "" {
			t.Fatalf("%v %+v", err, back)
		}
	}
}

func TestWire_RemoveOption(t *testing.T) {
	h := newHarness(t, "*CS")
	r := h.start("C0001")
	rows := []*nw520rv1.Nw520RSflrecRow{{S1Opt: "4", S1Code: "GOLD"}}
	resp, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: "C0001", ScreenState: r.ScreenState, PageToken: r.PageToken, Rows: rows})
	if err != nil {
		t.Fatal(err)
	}
	sh := resp.GetShown().GetSflctl()
	if resp.Next != "SFLCTL" || sh == nil || resp.Message != "Type removed" || sh.Message != "Type removed" {
		t.Fatalf("%+v", resp)
	}
	if has, _ := h.verify.Exists(context.Background(), "C0001", "GOLD"); has {
		t.Fatal("GOLD is still assigned")
	}
	if has, _ := h.verify.Exists(context.Background(), "C0002", "PLAT"); !has {
		t.Fatal("another customer's type was removed")
	}
	pg := h.page("C0001", sh.ScreenState, sh.PageToken)
	if got := strings.Join(codesOf(pg.Rows), ","); got != "OLDTYPE,SILVER" {
		t.Fatalf("rows %s", got)
	}
}

func TestWire_ValuesRefusalKeepsTheRowsForALaterRead(t *testing.T) {
	h := newHarness(t, "*CS")
	r := h.start("C0001")
	rows := []*nw520rv1.Nw520RSflrecRow{{S1Opt: "4", S1Code: "GOLD"}, {S1Opt: "x", S1Code: "SILVER"}}
	_, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: "C0001", ScreenState: r.ScreenState, PageToken: r.PageToken, Rows: rows})
	field, state, ok := screengrpc.StateOf(err)
	st, _ := status.FromError(err)
	if code(err) != codes.InvalidArgument || !ok || field != "s1opt" || state == "" || st.Message() != "Value entered for field is not valid." {
		t.Fatalf("%v", err)
	}
	if has, _ := h.verify.Exists(context.Background(), "C0001", "GOLD"); !has {
		t.Fatal("a refused read deleted a record")
	}
	// F6 (no Enter) then F12: the READC after the add dialog gets the refused read's rows.
	a, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001", ScreenState: state, Key: nw520rv1.Nw520RKey_NW520R_KEY_CF06})
	if err != nil || a.Next != "ADDREC" {
		t.Fatalf("%v %+v", err, a)
	}
	back, err := h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: a.ScreenState, Key: nw520rv1.Nw520RKey_NW520R_KEY_CF12})
	if err != nil || back.Message != "Type removed" {
		t.Fatalf("%v %+v", err, back)
	}
	if has, _ := h.verify.Exists(context.Background(), "C0001", "GOLD"); has {
		t.Fatal("GOLD should be removed")
	}
	if has, _ := h.verify.Exists(context.Background(), "C0001", "SILVER"); !has {
		t.Fatal("SILVER must stay: its option X is not 4")
	}
}

func TestWire_ExitKeysReturnTheParameter(t *testing.T) {
	h := newHarness(t, "*NONE")
	for _, k := range []nw520rv1.Nw520RKey{nw520rv1.Nw520RKey_NW520R_KEY_CF03, nw520rv1.Nw520RKey_NW520R_KEY_CF12} {
		r := h.start("C0001")
		got, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001", ScreenState: r.ScreenState, Key: k})
		if err != nil || got.Next != "return" || got.ReturnPcust != "C0001" || got.PageToken != "" {
			t.Fatalf("%v %+v", err, got)
		}
		rec, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: "C0001", ScreenState: r.ScreenState, Key: k})
		if err != nil || rec.Next != "return" || rec.ReturnPcust != "C0001" {
			t.Fatalf("%v %+v", err, rec)
		}
	}
}

func TestWire_Fmt01(t *testing.T) {
	h := newHarness(t, "*NONE")
	f, err := h.screen.Fmt01(h.ctx(), &nw520rv1.Nw520RFmt01Request{Pcust: "C9999"})
	if err != nil || f.Next != "SFLCTL" || f.GetShown().GetSflctl() == nil || len(f.Msglin) != 78 || trim(f.Msglin) != "No territories assigned" {
		t.Fatalf("%v %+v", err, f)
	}
	f, err = h.screen.Fmt01(h.ctx(), &nw520rv1.Nw520RFmt01Request{Pcust: "C9999", ScreenState: f.ScreenState, Key: nw520rv1.Nw520RKey_NW520R_KEY_CF03})
	if err != nil || f.Next != "return" || f.ReturnPcust != "C9999" {
		t.Fatalf("%v %+v", err, f)
	}
}

func TestWire_ProgramRPC(t *testing.T) {
	h := newHarness(t, "*NONE")
	r, err := h.prog.Nw520R(h.ctx(), &nw520rv1.Nw520RRequest{Pcust: "C0001"})
	if err != nil || r.Status != "OK" || r.Pcust != "C0001" {
		t.Fatalf("%v %+v", err, r)
	}
	if _, err := h.prog.Nw520R(h.ctx(), &nw520rv1.Nw520RRequest{Pcust: "TOOLONG"}); code(err) != codes.InvalidArgument {
		t.Fatalf("%v", err)
	}
}

func TestWire_DescribeScreen(t *testing.T) {
	h := newHarness(t, "*NONE")
	d, err := h.screen.DescribeScreen(h.ctx(), &nw520rv1.Nw520RDescribeScreenRequest{})
	if err != nil || d.Program != "NW520R" || d.DisplayFile != "NW520D" || len(d.Formats) != 4 {
		t.Fatalf("%v %+v", err, d)
	}
	var names []string
	for _, f := range d.Formats {
		names = append(names, f.Name)
	}
	if strings.Join(names, ",") != "SFLREC,SFLCTL,FMT01,ADDREC" {
		t.Fatal(names)
	}
}

func TestWire_StatusCodes(t *testing.T) {
	h := newHarness(t, "*CS")
	r := h.start("C0001")
	add, _ := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001", ScreenState: r.ScreenState, Key: nw520rv1.Nw520RKey_NW520R_KEY_CF06})
	tampered := r.ScreenState[:len(r.ScreenState)-2] + "AA"
	if tampered == r.ScreenState {
		tampered = r.ScreenState[:len(r.ScreenState)-2] + "BB"
	}
	cases := []struct {
		name string
		call func() error
		want codes.Code
	}{
		{"pcust too long (Sflctl)", func() error {
			_, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "TOOLONG"})
			return err
		}, codes.InvalidArgument},
		{"pcust not single-byte", func() error {
			_, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "Ä"})
			return err
		}, codes.InvalidArgument},
		{"tampered state", func() error {
			_, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001", ScreenState: tampered})
			return err
		}, codes.InvalidArgument},
		{"garbage state", func() error {
			_, err := h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: "not-a-state"})
			return err
		}, codes.InvalidArgument},
		{"page token as state", func() error {
			_, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: "C0001", ScreenState: r.PageToken})
			return err
		}, codes.InvalidArgument},
		{"state as page token", func() error {
			_, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: "C0001", ScreenState: r.ScreenState, PageToken: r.ScreenState})
			return err
		}, codes.InvalidArgument},
		{"state of another customer", func() error {
			_, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0002", ScreenState: r.ScreenState})
			return err
		}, codes.InvalidArgument},
		{"page of another customer", func() error {
			_, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: "C0002", ScreenState: r.ScreenState, PageToken: r.PageToken})
			return err
		}, codes.InvalidArgument},
		{"subfile row too long", func() error {
			_, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: "C0001", ScreenState: r.ScreenState,
				Rows: []*nw520rv1.Nw520RSflrecRow{{S1Opt: "4", S1Code: "ELEVENCHARS"}}})
			return err
		}, codes.InvalidArgument},
		{"a1code too long", func() error {
			_, err := h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: add.ScreenState, A1Code: "ELEVENCHARS"})
			return err
		}, codes.InvalidArgument},
		{"a1code with a euro sign", func() error {
			_, err := h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: add.ScreenState, A1Code: "€"})
			return err
		}, codes.InvalidArgument},
		{"Addrec key on the list", func() error {
			_, err := h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: r.ScreenState, A1Code: "PLAT"})
			return err
		}, codes.FailedPrecondition},
		{"Sflctl key on the add format", func() error {
			_, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001", ScreenState: add.ScreenState})
			return err
		}, codes.FailedPrecondition},
		{"no token", func() error {
			_, err := h.screen.Sflctl(context.Background(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001"})
			return err
		}, codes.Unauthenticated},
	}
	for _, c := range cases {
		if got := code(c.call()); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestWire_StoreFailuresAreUnavailable(t *testing.T) {
	h := newHarness(t, "*CS")
	r := h.start("C0001")
	add, _ := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001", ScreenState: r.ScreenState, Key: nw520rv1.Nw520RKey_NW520R_KEY_CF06})
	lock := db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913}
	h.fake.FailQuery(h.tables.Cusmst.Qualified(), lock)
	if _, err := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001"}); code(err) != codes.Unavailable {
		t.Errorf("CUSMST: %v", err)
	}
	if _, err := h.prog.Nw520R(h.ctx(), &nw520rv1.Nw520RRequest{Pcust: "C0001"}); code(err) != codes.Unavailable {
		t.Errorf("program: %v", err)
	}
	h.fake.FailQuery(h.tables.Cusmst.Qualified(), nil)
	h.fake.FailQuery(h.tables.Codtbl.Qualified(), lock)
	if _, err := h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: add.ScreenState, A1Code: "PLAT"}); code(err) != codes.Unavailable {
		t.Errorf("CODTBL: %v", err)
	}
	h.fake.FailQuery(h.tables.Codtbl.Qualified(), nil)
	h.fake.FailQuery(h.tables.Cusdem.Qualified(), lock)
	if _, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: "C0001", ScreenState: r.ScreenState, PageToken: r.PageToken}); code(err) != codes.Unavailable {
		t.Errorf("CUSDEM page: %v", err)
	}
	h.fake.FailQuery(h.tables.Cusdem.Qualified(), nil)
	h.fake.FailExec(lock)
	if _, err := h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: add.ScreenState, A1Code: "PLAT"}); code(err) != codes.Unavailable {
		t.Errorf("write: %v", err)
	}
	if _, err := h.screen.Sflrec(h.ctx(), &nw520rv1.Nw520RSflrecRequest{Pcust: "C0001", ScreenState: r.ScreenState,
		Rows: []*nw520rv1.Nw520RSflrecRow{{S1Opt: "4", S1Code: "GOLD"}}}); code(err) != codes.Unavailable {
		t.Errorf("delete: %v", err)
	}
	h.fake.FailExec(nil)
	if has, _ := h.verify.Exists(context.Background(), "C0001", "GOLD"); !has {
		t.Error("a failed delete removed the record")
	}
}

func TestWire_ADuplicateWrittenByAnotherJobIsAlreadyExists(t *testing.T) {
	h := newHarness(t, "*CS")
	r := h.start("C0001")
	add, _ := h.screen.Sflctl(h.ctx(), &nw520rv1.Nw520RSflctlRequest{Pcust: "C0001", ScreenState: r.ScreenState, Key: nw520rv1.Nw520RKey_NW520R_KEY_CF06})
	// The CHAIN finds no record; the WRITE then meets one that appeared in between.
	h.fake.FailExec(db2fake.DBError{SQLSTATE: "23505", SQLCODE: -803})
	_, err := h.screen.Addrec(h.ctx(), &nw520rv1.Nw520RAddrecRequest{Pcust: "C0001", ScreenState: add.ScreenState, A1Code: "PLAT"})
	if code(err) != codes.AlreadyExists {
		t.Fatalf("%v", err)
	}
}
