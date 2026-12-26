package nw490r_test

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"milton_prism/core/services/nw490r"
	"milton_prism/core/services/nw490r/infrastructure/repositories"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	nw490rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw490r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

type doer struct{ s *db2access.Store }

func (d doer) Do(fn func(*db2access.Store) error) error { return fn(d.s) }

type env struct {
	fake    *db2fake.Fake
	table   db2access.Table
	cfg     screenstate.Config
	prog    nw490rv1.Nw490RServiceClient
	screen  nw490rv1.Nw490RScreenClient
	cleanup func()
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	table, err := repositories.ProductTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.ShuffleUnordered(7)
	dbCfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER",
		Password: "pw-for-tests", CommitMode: db2access.CommitNone, CCSID: 273}
	store, err := db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, dbCfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := screenstate.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewDb2ProductRepository(doer{store}, table)
	lis := bufconn.Listen(1 << 20)
	gs := grpc.NewServer()
	if err := nw490r.Register(gs, repo, cfg); err != nil {
		t.Fatal(err)
	}
	go func() { _ = gs.Serve(lis) }()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	e := &env{fake: fake, table: table, cfg: cfg,
		prog: nw490rv1.NewNw490RServiceClient(conn), screen: nw490rv1.NewNw490RScreenClient(conn)}
	t.Cleanup(func() { _ = conn.Close(); gs.Stop(); _ = store.Close() })
	return e
}

func (e *env) seed(t *testing.T, number int, name string) {
	t.Helper()
	ins, err := e.table.Insert([]db2access.Assign{
		{Column: "PMPRD#", Value: strconv.Itoa(number)}, {Column: "PMNAME", Value: name}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.fake.Seed(ins); err != nil {
		t.Fatal(err)
	}
}

func (e *env) seedN(t *testing.T, n int) {
	t.Helper()
	for i := n; i >= 1; i-- { // out of order on purpose
		e.seed(t, i, fmt.Sprintf("P%04d", i))
	}
}

func code(err error) codes.Code { return status.Code(err) }

func start(t *testing.T, e *env, pkey int32) *nw490rv1.Nw490RW1CtlResponse {
	t.Helper()
	r, err := e.screen.W1Ctl(context.Background(), &nw490rv1.Nw490RW1CtlRequest{Pkey: pkey})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func names(rows []*nw490rv1.Nw490RW1SflRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.GetW1Name()[:5])
	}
	return out
}

func TestProgramRPC(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 3)
	r, err := e.prog.Nw490R(context.Background(), &nw490rv1.Nw490RRequest{Pkey: 42})
	if err != nil || r.GetStatus() != "OK" || r.GetPkey() != 42 {
		t.Fatalf("got %v %v", r, err)
	}
	for _, bad := range []int32{100000, -100000} {
		_, err = e.prog.Nw490R(context.Background(), &nw490rv1.Nw490RRequest{Pkey: bad})
		if code(err) != codes.InvalidArgument {
			t.Fatalf("pkey %d: %v", bad, err)
		}
	}
	r, err = e.prog.Nw490R(context.Background(), &nw490rv1.Nw490RRequest{Pkey: 99999})
	if err != nil || r.GetPkey() != 99999 {
		t.Fatalf("limit: %v %v", r, err)
	}
	e.fake.FailQuery("NWLIB.PRDMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err = e.prog.Nw490R(context.Background(), &nw490rv1.Nw490RRequest{Pkey: 1})
	if code(err) != codes.Unavailable {
		t.Fatalf("store failure: %v", err)
	}
}

func TestDescribeScreen(t *testing.T) {
	e := newEnv(t)
	d, err := e.screen.DescribeScreen(context.Background(), &nw490rv1.Nw490RDescribeScreenRequest{})
	if err != nil || d.GetProgram() != "NW490R" || len(d.GetFormats()) != 3 {
		t.Fatalf("got %v %v", d, err)
	}
}

func TestStartLoadsAndSetsIndicators(t *testing.T) {
	e := newEnv(t)
	empty := start(t, e, 7)
	if empty.GetInd_31() || !empty.GetInd_32() || empty.GetInd_33() || !empty.GetInd_34() || empty.GetNext() != "W1CTL" {
		t.Fatalf("empty file indicators: %v", empty)
	}
	e.seedN(t, 3)
	r := start(t, e, 7)
	if !r.GetInd_31() || !r.GetInd_32() || r.GetInd_33() || !r.GetInd_34() || r.GetW1Pos() != "" || r.GetPageToken() == "" || r.GetScreenState() == "" {
		t.Fatalf("indicators: %v", r)
	}
}

func TestStartIgnoresKeyAndFields(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 2)
	r, err := e.screen.W1Ctl(context.Background(), &nw490rv1.Nw490RW1CtlRequest{
		Key: nw490rv1.Nw490RKey_NW490R_KEY_CF12, W1Pos: "WAY TOO LONG FOR THE FIELD AT ALL", Pkey: 5})
	if err != nil || r.GetNext() != "W1CTL" {
		t.Fatalf("first call is the program starting: %v %v", r, err)
	}
}

func TestPagingAndRowCap(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 305)
	c := start(t, e, 0)
	ctx := context.Background()
	total, token, pages := 0, c.GetPageToken(), 0
	var last *nw490rv1.Nw490RW1SflResponse
	for token != "" {
		r, err := e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{PageToken: token, ScreenState: c.GetScreenState()})
		if err != nil {
			t.Fatal(err)
		}
		if r.GetPageSize() != 10 || r.GetNext() != "W1CTL" || len(r.GetRows()) > 10 {
			t.Fatalf("page %d: %v", pages, r)
		}
		if pages == 0 && (names(r.GetRows())[0] != "P0001" || names(r.GetRows())[9] != "P0010") {
			t.Fatalf("first page %v", names(r.GetRows()))
		}
		total += len(r.GetRows())
		pages++
		token, last = r.GetNextPageToken(), r
	}
	if total != 300 || pages != 30 || !last.GetEndOfList() {
		t.Fatalf("total %d pages %d", total, pages)
	}
}

func TestPastLastPageShowsLastPageWithMessage(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 12)
	c := start(t, e, 0)
	tok, err := screenstate.Seal(e.cfg, struct {
		Pos  string `json:"pos"`
		Page int    `json:"page"`
	}{"", 9})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.screen.W1Sfl(context.Background(), &nw490rv1.Nw490RW1SflRequest{PageToken: tok, ScreenState: c.GetScreenState()})
	if err != nil || len(r.GetRows()) != 2 || !r.GetEndOfList() || r.GetMessage() == "" || r.GetNextPageToken() != "" {
		t.Fatalf("got %v %v", r, err)
	}
}

func TestEbcdicOrderAndPositioning(t *testing.T) {
	e := newEnv(t)
	for i, n := range []string{"1ST", "ABC", "abc", "ZZZ", "abc"} { // two equal keys
		e.seed(t, i+1, n)
	}
	c := start(t, e, 0)
	r, err := e.screen.W1Sfl(context.Background(), &nw490rv1.Nw490RW1SflRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	var keys []int64
	for _, row := range r.GetRows() {
		got = append(got, row.GetW1Name()[:3])
		keys = append(keys, row.GetW1Key())
	}
	// EBCDIC: lower case, upper case, then digits (1ST last under the *HEX sequence); equal names in arrival order.
	if fmt.Sprint(got) != "[abc abc ABC ZZZ 1ST]" {
		t.Fatalf("not EBCDIC order: %v", got)
	}
	if keys[0] != 3 || keys[1] != 5 {
		t.Fatalf("equal names must keep arrival order: %v", keys)
	}
	// Position at ABC (typed in lower case: the display station upper-cases it).
	r2, err := e.screen.W1Ctl(context.Background(), &nw490rv1.Nw490RW1CtlRequest{W1Pos: "abc", Pkey: 1, ScreenState: c.GetScreenState()})
	if err != nil || r2.GetW1Pos() != "ABC" {
		t.Fatalf("got %v %v", r2, err)
	}
	s, err := e.screen.W1Sfl(context.Background(), &nw490rv1.Nw490RW1SflRequest{PageToken: r2.GetPageToken(), ScreenState: r2.GetScreenState()})
	if err != nil || len(s.GetRows()) != 3 || s.GetRows()[0].GetW1Name()[:3] != "ABC" {
		t.Fatalf("positioned page %v %v", s, err)
	}
}

func TestEnterWithoutChangeRedisplays(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 3)
	c := start(t, e, 9)
	r, err := e.screen.W1Ctl(context.Background(), &nw490rv1.Nw490RW1CtlRequest{Pkey: 9, ScreenState: c.GetScreenState()})
	if err != nil || r.GetNext() != "W1CTL" || !r.GetInd_31() || !r.GetInd_32() || !r.GetInd_34() || r.GetInd_33() {
		t.Fatalf("got %v %v", r, err)
	}
}

func TestCancelReturnsPkeyUnchanged(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 3)
	c := start(t, e, 9)
	r, err := e.screen.W1Ctl(context.Background(), &nw490rv1.Nw490RW1CtlRequest{
		Key: nw490rv1.Nw490RKey_NW490R_KEY_CF12, Pkey: 9, W1Pos: "X", ScreenState: c.GetScreenState()})
	if err != nil || r.GetNext() != "return" || r.GetReturnPkey() != 9 {
		t.Fatalf("got %v %v", r, err)
	}
	s, err := e.screen.W1Sfl(context.Background(), &nw490rv1.Nw490RW1SflRequest{
		Key: nw490rv1.Nw490RKey_NW490R_KEY_CF12, Pkey: -9, PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*nw490rv1.Nw490RW1SflRow{{W1Opt: "1", W1Key: 2}}})
	if err != nil || s.GetNext() != "return" || s.GetReturnPkey() != -9 {
		t.Fatalf("got %v %v", s, err)
	}
}

func TestSelectRowReturnsItsKey(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 15)
	c := start(t, e, 9)
	ctx := context.Background()
	p2, err := e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(), Pkey: 9})
	if err != nil {
		t.Fatal(err)
	}
	// Page 2, row 12 is chosen; the first changed row with 1 wins, the later one is not read.
	p2, err = e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{PageToken: p2.GetNextPageToken(), ScreenState: p2.GetScreenState(), Pkey: 9})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{
		PageToken: c.GetPageToken(), ScreenState: p2.GetScreenState(), Pkey: 9,
		Rows: []*nw490rv1.Nw490RW1SflRow{{W1Opt: " ", W1Key: 1}, {W1Opt: "1", W1Key: 4}, {W1Opt: "1", W1Key: 5}}})
	if err != nil || r.GetNext() != "return" || r.GetReturnPkey() != 4 {
		t.Fatalf("got %v %v", r, err)
	}
	// A row left blank selects nothing: the page is shown again.
	r, err = e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{
		PageToken: c.GetPageToken(), ScreenState: p2.GetScreenState(), Pkey: 9,
		Rows: []*nw490rv1.Nw490RW1SflRow{{W1Opt: " ", W1Key: 1}}})
	if err != nil || r.GetNext() != "W1CTL" || len(r.GetRows()) != 10 {
		t.Fatalf("got %v %v", r, err)
	}
}

func TestSelectRowFromSecondPage(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 15)
	c := start(t, e, 9)
	ctx := context.Background()
	p1, err := e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	r, err := e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{
		PageToken: p1.GetNextPageToken(), ScreenState: p1.GetScreenState(), Pkey: 9,
		Rows: []*nw490rv1.Nw490RW1SflRow{{W1Opt: "1", W1Key: 12}}})
	if err != nil || r.GetNext() != "return" || r.GetReturnPkey() != 12 {
		t.Fatalf("got %v %v", r, err)
	}
}

func TestInvalidOptionIsRefusedByDisplayStation(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 3)
	c := start(t, e, 9)
	_, err := e.screen.W1Sfl(context.Background(), &nw490rv1.Nw490RW1SflRequest{
		PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(), Pkey: 9,
		Rows: []*nw490rv1.Nw490RW1SflRow{{W1Opt: "2", W1Key: 1}}})
	field, state, ok := screengrpc.StateOf(err)
	if code(err) != codes.InvalidArgument || !ok || field == "" || state == "" {
		t.Fatalf("got %v", err)
	}
	if status.Convert(err).Message() != screenstate.InvalidValueMessage {
		t.Fatalf("message %q", status.Convert(err).Message())
	}
}

func TestRequestValidation(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 3)
	c := start(t, e, 9)
	ctx := context.Background()
	cases := map[string]error{}
	_, cases["pkey high"] = e.screen.W1Ctl(ctx, &nw490rv1.Nw490RW1CtlRequest{Pkey: 100000})
	_, cases["pos long"] = e.screen.W1Ctl(ctx, &nw490rv1.Nw490RW1CtlRequest{Pkey: 1, W1Pos: "123456789012345678901", ScreenState: c.GetScreenState()})
	_, cases["tampered ctl"] = e.screen.W1Ctl(ctx, &nw490rv1.Nw490RW1CtlRequest{Pkey: 1, ScreenState: c.GetScreenState() + "x"})
	_, cases["tampered sfl"] = e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{ScreenState: "abc"})
	_, cases["bad token"] = e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{PageToken: "abc", ScreenState: c.GetScreenState()})
	_, cases["pkey sfl"] = e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{Pkey: -100000})
	_, cases["row not on page"] = e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*nw490rv1.Nw490RW1SflRow{{W1Opt: "1", W1Key: 999}}})
	_, cases["option long"] = e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*nw490rv1.Nw490RW1SflRow{{W1Opt: "11", W1Key: 1}}})
	_, cases["euro"] = e.screen.W1Ctl(ctx, &nw490rv1.Nw490RW1CtlRequest{Pkey: 1, W1Pos: "€", ScreenState: c.GetScreenState()})
	for name, err := range cases {
		if code(err) != codes.InvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestStoreFailuresOnTheWire(t *testing.T) {
	e := newEnv(t)
	e.seedN(t, 3)
	c := start(t, e, 9)
	ctx := context.Background()
	e.fake.FailQuery("NWLIB.PRDMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err := e.screen.W1Ctl(ctx, &nw490rv1.Nw490RW1CtlRequest{W1Pos: "B", Pkey: 1, ScreenState: c.GetScreenState()})
	if code(err) != codes.Unavailable {
		t.Fatalf("ctl: %v", err)
	}
	e.fake.FailQuery("NWLIB.PRDMST", db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
	_, err = e.screen.W1Sfl(ctx, &nw490rv1.Nw490RW1SflRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState()})
	if code(err) != codes.Internal {
		t.Fatalf("sfl: %v", err)
	}
	e.fake.SetLatency(300 * time.Millisecond)
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	_, err = e.screen.W1Ctl(short, &nw490rv1.Nw490RW1CtlRequest{Pkey: 1})
	if code(err) != codes.DeadlineExceeded {
		t.Fatalf("timeout: %v", err)
	}
}
