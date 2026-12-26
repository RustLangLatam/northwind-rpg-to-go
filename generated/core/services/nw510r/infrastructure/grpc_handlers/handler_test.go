package grpchandlers_test

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"milton_prism/core/services/nw510r/application"
	grpchandlers "milton_prism/core/services/nw510r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw510r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw510r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

const (
	enter = pb.Nw510RKey_NW510R_KEY_ENTER
	cf03  = pb.Nw510RKey_NW510R_KEY_CF03
	cf06  = pb.Nw510RKey_NW510R_KEY_CF06
	cf12  = pb.Nw510RKey_NW510R_KEY_CF12
)

type env struct {
	fake    *db2fake.Fake
	tables  repositories.Tables
	repo    *repositories.DB2
	screen  pb.Nw510RScreenClient
	program pb.Nw510RServiceClient
}

func newEnv(t *testing.T) *env {
	t.Helper()
	t.Setenv("DB2_HOST", "ibmi.example")
	t.Setenv("DB2_LIBRARY", "NWLIB")
	t.Setenv("DB2_USER", "NWUSER")
	t.Setenv("DB2_PASSWORD", "pw-for-tests")
	t.Setenv("DB2_COMMIT_MODE", "*CS")
	t.Setenv("DB2_CCSID", "273")
	cfg, err := db2access.ConfigFromEnv(os.Getenv)
	require.NoError(t, err)
	tables, err := repositories.NewTables("NWLIB")
	require.NoError(t, err)
	fake := db2fake.New()
	fake.Declare(tables.Empmst, tables.Codtbl, tables.Empter)
	fake.Journal(tables.Empter.Qualified(), true)
	fake.ShuffleUnordered(3)
	holder := &svcruntime.Holder[*db2access.Store]{}
	holder.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, tables.Empter)
	}, time.Millisecond)
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	require.Eventually(t, func() bool { return holder.Ready(context.Background()) == nil }, 5*time.Second, time.Millisecond)

	descriptor, err := os.ReadFile("../../screens/nw510r.descriptor.json")
	require.NoError(t, err)
	sc, err := screenstate.New([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	repo := repositories.NewDB2(holder, tables)
	svc, err := application.NewService(repo, sc, descriptor)
	require.NoError(t, err)
	screens, err := grpchandlers.NewScreenHandler(svc, descriptor)
	require.NoError(t, err)

	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(grpc.ChainUnaryInterceptor(grpchandlers.RequestContext))
	pb.RegisterNw510RServiceServer(srv, grpchandlers.NewProgramHandler(svc))
	pb.RegisterNw510RScreenServer(srv, screens)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	peer := struct{ Addr string }{Addr: "passthrough:///bufnet"}
	conn, err := grpc.NewClient(peer.Addr,
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return &env{fake: fake, tables: tables, repo: repo, screen: pb.NewNw510RScreenClient(conn), program: pb.NewNw510RServiceClient(conn)}
}

func (e *env) seed(t *testing.T, tb db2access.Table, kv ...string) {
	t.Helper()
	var set []db2access.Assign
	for i := 0; i < len(kv); i += 2 {
		set = append(set, db2access.Assign{Column: kv[i], Value: kv[i+1]})
	}
	st, err := tb.Insert(set)
	require.NoError(t, err)
	require.NoError(t, e.fake.Seed(st))
}

// seedData: employee 100 has territories 48084, 01581 and 99999 (not in CODTBL); employee
// 200 has 01730. CODTBL has TER codes and a REG code that must not count as a territory.
func (e *env) seedData(t *testing.T) {
	e.seed(t, e.tables.Empmst, "EMEMP#", "100", "EMLNAM", "Davolio")
	e.seed(t, e.tables.Empmst, "EMEMP#", "200", "EMLNAM", "Fuller")
	e.seed(t, e.tables.Codtbl, "CTTYPE", "TER", "CTCODE", "01581", "CTDESC", "Westboro")
	e.seed(t, e.tables.Codtbl, "CTTYPE", "TER", "CTCODE", "01730", "CTDESC", "Bedford")
	e.seed(t, e.tables.Codtbl, "CTTYPE", "TER", "CTCODE", "48084", "CTDESC", strings.Repeat("T", 60))
	e.seed(t, e.tables.Codtbl, "CTTYPE", "REG", "CTCODE", "10001", "CTDESC", "A region")
	e.seed(t, e.tables.Empter, "ETEMP#", "100", "ETTERR", "48084")
	e.seed(t, e.tables.Empter, "ETEMP#", "200", "ETTERR", "01730")
	e.seed(t, e.tables.Empter, "ETEMP#", "100", "ETTERR", "99999")
	e.seed(t, e.tables.Empter, "ETEMP#", "100", "ETTERR", "01581")
}

func (e *env) territories(t *testing.T, emp string) []string {
	t.Helper()
	n, err := strconv.Atoi(emp)
	require.NoError(t, err)
	got, err := e.repo.Territories(context.Background(), int32(n))
	require.NoError(t, err)
	var out []string
	for _, g := range got {
		out = append(out, strings.TrimRight(g, " "))
	}
	return out
}

func code(t *testing.T, err error) codes.Code {
	t.Helper()
	st, ok := status.FromError(err)
	require.True(t, ok, "%v", err)
	return st.Code()
}

// firstScreen starts the program: an empty screen_state.
func (e *env) firstScreen(t *testing.T, pemp int32) *pb.Nw510RSflctlResponse {
	t.Helper()
	r, err := e.screen.Sflctl(context.Background(), &pb.Nw510RSflctlRequest{Pemp: pemp})
	require.NoError(t, err)
	return r
}

func (e *env) page(t *testing.T, pemp int32, tok, state string) *pb.Nw510RSflrecResponse {
	t.Helper()
	r, err := e.screen.Sflrec(context.Background(), &pb.Nw510RSflrecRequest{Pemp: pemp, PageToken: tok, ScreenState: state})
	require.NoError(t, err)
	return r
}

func codesOf(rows []*pb.Nw510RSflrecRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, strings.TrimRight(r.S1Code, " "))
	}
	return out
}

func TestDescribeScreenServesTheDescriptor(t *testing.T) {
	e := newEnv(t)
	d, err := e.screen.DescribeScreen(context.Background(), &pb.Nw510RDescribeScreenRequest{})
	require.NoError(t, err)
	require.Equal(t, "NW510R", d.Program)
	require.Equal(t, "NW510D", d.DisplayFile)
	require.Len(t, d.Formats, 4)
}

func TestProgramRpc(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	r, err := e.program.Nw510R(context.Background(), &pb.Nw510RRequest{Pemp: 100})
	require.NoError(t, err)
	require.Equal(t, "OK", r.Status)
	require.EqualValues(t, 100, r.Pemp)
	r, err = e.program.Nw510R(context.Background(), &pb.Nw510RRequest{Pemp: 555})
	require.NoError(t, err)
	require.Equal(t, "Employee not on file", r.Status)
	for _, bad := range []int32{0, -5, 100000} {
		_, err = e.program.Nw510R(context.Background(), &pb.Nw510RRequest{Pemp: bad})
		require.Equal(t, codes.InvalidArgument, code(t, err), "pemp %d", bad)
	}
}

func TestFirstCallLoadsTheSubfileInEBCDICOrder(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	// The first call is the program starting: it ignores the key and runs the load.
	r, err := e.screen.Sflctl(context.Background(), &pb.Nw510RSflctlRequest{Pemp: 100, Key: cf12})
	require.NoError(t, err)
	require.Equal(t, "SFLCTL", r.Next)
	require.EqualValues(t, 100, r.H1Key)
	require.Equal(t, "Davolio"+strings.Repeat(" ", 33), r.H1Name)
	require.True(t, r.Ind_31 && r.Ind_32 && r.Ind_34)
	require.False(t, r.Ind_33)
	require.NotEmpty(t, r.PageToken)
	require.NotEmpty(t, r.ScreenState)

	p := e.page(t, 100, r.PageToken, r.ScreenState)
	require.Equal(t, []string{"01581", "48084", "99999"}, codesOf(p.Rows)) // other employee's row absent
	require.EqualValues(t, 12, p.PageSize)
	require.True(t, p.EndOfList)
	require.Empty(t, p.NextPageToken)
	require.Equal(t, "SFLCTL", p.Next)
	require.Equal(t, "Westboro"+strings.Repeat(" ", 42), p.Rows[0].S1Desc)
	require.Equal(t, strings.Repeat("T", 50), p.Rows[1].S1Desc) // CTDESC 60 -> S1DESC 50
	// MOVEL without P keeps the tail of the previous row's S1DESC (see the carry-over test).
	require.Equal(t, "*NOT ON FILE"+strings.Repeat("T", 38), p.Rows[2].S1Desc)
	require.Equal(t, " ", p.Rows[0].S1Opt)
	require.Equal(t, "Westboro", strings.TrimRight(p.Rows[0].S1Desc, " "))
}

func TestFmt01StartShowsTheListAndTheMessage(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	r, err := e.screen.Fmt01(context.Background(), &pb.Nw510RFmt01Request{Pemp: 300})
	require.NoError(t, err)
	require.Equal(t, "SFLCTL", r.Next)
	require.Equal(t, "No territories assigned", r.Message)
	require.Len(t, r.Msglin, 78)
	require.Equal(t, "Employee not on file", strings.TrimRight(r.Shown.Sflctl.H1Name, " "))
	require.False(t, r.Shown.Sflctl.Ind_31) // RRN = 0: no SFLDSP
	require.True(t, r.Shown.Sflctl.Ind_32 && r.Shown.Sflctl.Ind_34)
	// The next press on FMT01 (Enter) reloads and the message is gone: it was written once.
	r2, err := e.screen.Fmt01(context.Background(), &pb.Nw510RFmt01Request{Pemp: 300, ScreenState: r.ScreenState})
	require.NoError(t, err)
	require.Equal(t, "No territories assigned", r2.Message) // LODSFL sets it again: still no rows
}

func TestPagingTwelveRowsAPage(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 30; i++ {
		e.seed(t, e.tables.Empter, "ETEMP#", "7", "ETTERR", string(rune('A'+i/10))+string(rune('0'+i%10)))
	}
	s := e.firstScreen(t, 7)
	p1 := e.page(t, 7, s.PageToken, s.ScreenState)
	require.Len(t, p1.Rows, 12)
	require.False(t, p1.EndOfList)
	p2 := e.page(t, 7, p1.NextPageToken, s.ScreenState)
	require.Len(t, p2.Rows, 12)
	p3 := e.page(t, 7, p2.NextPageToken, s.ScreenState)
	require.Len(t, p3.Rows, 6)
	require.True(t, p3.EndOfList)
	require.Empty(t, p3.NextPageToken)
	require.Equal(t, "C9", strings.TrimRight(p3.Rows[5].S1Code, " "))
}

func TestOptionFourRemovesTheTerritory(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	s := e.firstScreen(t, 100)
	p := e.page(t, 100, s.PageToken, s.ScreenState)
	rows := []*pb.Nw510RSflrecRow{{S1Opt: " "}, {S1Opt: "4"}} // second row: 48084
	r, err := e.screen.Sflrec(context.Background(), &pb.Nw510RSflrecRequest{Pemp: 100, PageToken: s.PageToken, ScreenState: p.ScreenState, Rows: rows})
	require.NoError(t, err)
	require.Equal(t, "Territory removed", r.Message)
	require.Equal(t, "SFLCTL", r.Next)
	require.Equal(t, []string{"01581", "99999"}, codesOf(r.Rows))
	require.NotNil(t, r.Shown.GetSflctl())
	require.NotEmpty(t, r.Shown.Sflctl.PageToken)
	require.Equal(t, []string{"01581", "99999"}, e.territories(t, "100")) // 48084 deleted for employee 100
	require.Equal(t, []string{"01730"}, e.territories(t, "200"))          // other employee untouched
}

func TestRemovingTheLastTerritoryShowsNoTerritories(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	s := e.firstScreen(t, 200)
	r, err := e.screen.Sflrec(context.Background(), &pb.Nw510RSflrecRequest{Pemp: 200, PageToken: s.PageToken,
		ScreenState: s.ScreenState, Rows: []*pb.Nw510RSflrecRow{{S1Opt: "4"}}})
	require.NoError(t, err)
	// LODSFL runs after PRCOPT and replaces "Territory removed" when nothing is left.
	require.Equal(t, "No territories assigned", r.Message)
	require.Empty(t, r.Rows)
	require.False(t, r.Shown.Sflctl.Ind_31)
}

func TestValuesRefusalWritesNothingAndKeepsTheRefusedInput(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	s := e.firstScreen(t, 100)
	_, err := e.screen.Sflrec(context.Background(), &pb.Nw510RSflrecRequest{Pemp: 100, PageToken: s.PageToken,
		ScreenState: s.ScreenState, Rows: []*pb.Nw510RSflrecRow{{S1Opt: "5"}}})
	require.Equal(t, codes.InvalidArgument, code(t, err))
	field, state, ok := screengrpc.StateOf(err)
	require.True(t, ok)
	require.Equal(t, "s1opt", strings.ToLower(field))
	require.NotEmpty(t, state)
	require.Contains(t, err.Error(), "Value entered for field is not valid.")
	require.Len(t, e.territories(t, "100"), 3)
}

func TestSelectedRowSurvivesAddAndIsRemovedAfterwards(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	s := e.firstScreen(t, 100)
	// F6 with 4 typed on a row and no Enter: the row reaches the READC after the add screen.
	r, err := e.screen.Sflrec(context.Background(), &pb.Nw510RSflrecRequest{Pemp: 100, PageToken: s.PageToken,
		ScreenState: s.ScreenState, Key: cf06, Rows: []*pb.Nw510RSflrecRow{{S1Opt: "4"}}})
	require.NoError(t, err)
	require.Equal(t, "ADDREC", r.Next)
	require.NotNil(t, r.Shown.GetAddrec())
	require.Len(t, e.territories(t, "100"), 3) // nothing happened yet
	a, err := e.screen.Addrec(context.Background(), &pb.Nw510RAddrecRequest{Pemp: 100, ScreenState: r.ScreenState, Key: cf12})
	require.NoError(t, err)
	require.Equal(t, "SFLCTL", a.Next)
	require.Equal(t, "Territory removed", a.Message)
	require.Equal(t, []string{"48084", "99999"}, e.territories(t, "100")) // first row (01581) removed
}

func TestAddTerritoryFlow(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	ctx := context.Background()
	s := e.firstScreen(t, 200)
	add, err := e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 200, ScreenState: s.ScreenState, Key: cf06})
	require.NoError(t, err)
	require.Equal(t, "ADDREC", add.Next)
	require.Equal(t, "ADDREC", "ADDREC")
	require.NotNil(t, add.Shown.GetAddrec())
	require.Equal(t, strings.Repeat(" ", 10), add.Shown.Addrec.A1Code)
	state := add.ScreenState

	// Unknown code: ERRMSG 51, the field keeps what was typed (upper-cased, no LC).
	a, err := e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 200, ScreenState: state, A1Code: "nope"})
	require.NoError(t, err)
	require.Equal(t, "ADDREC", a.Next)
	require.True(t, a.Ind_51)
	require.False(t, a.Ind_52)
	require.Equal(t, "Code not found", a.Message)
	require.Equal(t, "NOPE      ", a.A1Code)
	state = a.ScreenState

	// Blank is not on CODTBL either; a REG code is not a territory.
	a, err = e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 200, ScreenState: state, A1Code: "10001"})
	require.NoError(t, err)
	require.True(t, a.Ind_51)

	// Already assigned: ERRMSG 52 and 51 is off again.
	a, err = e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 200, ScreenState: a.ScreenState, A1Code: "01730"})
	require.NoError(t, err)
	require.True(t, a.Ind_52)
	require.False(t, a.Ind_51)
	require.Equal(t, "Already assigned", a.Message)
	require.Equal(t, []string{"01730"}, e.territories(t, "200"))

	// Valid: written, then the list reloads with the message.
	a, err = e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 200, ScreenState: a.ScreenState, A1Code: "01581"})
	require.NoError(t, err)
	require.Equal(t, "SFLCTL", a.Next)
	require.Equal(t, "Territory added", a.Message)
	require.Equal(t, "Territory added", strings.TrimRight(a.Shown.Sflctl.Message, " "))
	require.Equal(t, []string{"01581", "01730"}, e.territories(t, "200"))
	p := e.page(t, 200, a.Shown.Sflctl.PageToken, a.ScreenState)
	require.Equal(t, []string{"01581", "01730"}, codesOf(p.Rows))
}

func TestAddCancelWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	ctx := context.Background()
	s := e.firstScreen(t, 200)
	add, err := e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 200, ScreenState: s.ScreenState, Key: cf06})
	require.NoError(t, err)
	for _, k := range []pb.Nw510RKey{cf12, cf03} {
		a, err := e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 200, ScreenState: add.ScreenState, Key: k, A1Code: "01581"})
		require.NoError(t, err)
		require.Equal(t, "SFLCTL", a.Next) // 03 and 12 only leave ADDLNK; the program goes on
		require.Equal(t, []string{"01730"}, e.territories(t, "200"))
	}
}

func TestExitKeysEndTheProgram(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	s := e.firstScreen(t, 100)
	for _, k := range []pb.Nw510RKey{cf03, cf12} {
		r, err := e.screen.Sflctl(context.Background(), &pb.Nw510RSflctlRequest{Pemp: 100, ScreenState: s.ScreenState, Key: k})
		require.NoError(t, err)
		require.Equal(t, "return", r.Next)
		require.EqualValues(t, 100, r.ReturnPemp)
		// LR was set: the next call with that state starts the program again.
		again, err := e.screen.Fmt01(context.Background(), &pb.Nw510RFmt01Request{Pemp: 100, ScreenState: r.ScreenState, Key: cf03})
		require.NoError(t, err)
		require.Equal(t, "SFLCTL", again.Next)
	}
	f, err := e.screen.Fmt01(context.Background(), &pb.Nw510RFmt01Request{Pemp: 100, ScreenState: s.ScreenState, Key: cf12})
	require.NoError(t, err)
	require.Equal(t, "return", f.Next)
	require.EqualValues(t, 100, f.ReturnPemp)
	a := e.firstScreen(t, 100)
	sf, err := e.screen.Sflrec(context.Background(), &pb.Nw510RSflrecRequest{Pemp: 100, PageToken: a.PageToken, ScreenState: a.ScreenState, Key: cf03})
	require.NoError(t, err)
	require.Equal(t, "return", sf.Next)
	require.EqualValues(t, 100, sf.ReturnPemp)
}

func TestWrongScreenAndBadRequests(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	ctx := context.Background()
	s := e.firstScreen(t, 100)
	_, err := e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 100, ScreenState: s.ScreenState})
	require.Equal(t, codes.FailedPrecondition, code(t, err))

	add, err := e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 100, ScreenState: s.ScreenState, Key: cf06})
	require.NoError(t, err)
	_, err = e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 100, ScreenState: add.ScreenState})
	require.Equal(t, codes.FailedPrecondition, code(t, err))
	_, err = e.screen.Fmt01(ctx, &pb.Nw510RFmt01Request{Pemp: 100, ScreenState: add.ScreenState})
	require.Equal(t, codes.FailedPrecondition, code(t, err))
	_, err = e.screen.Sflrec(ctx, &pb.Nw510RSflrecRequest{Pemp: 100, ScreenState: add.ScreenState, PageToken: s.PageToken})
	require.Equal(t, codes.FailedPrecondition, code(t, err))

	// F6 is not enabled on ADDREC; the code is at most 10 single-byte characters.
	_, err = e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 100, ScreenState: add.ScreenState, Key: cf06})
	require.Equal(t, codes.InvalidArgument, code(t, err))
	_, err = e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 100, ScreenState: add.ScreenState, A1Code: "12345678901"})
	require.Equal(t, codes.InvalidArgument, code(t, err))
	_, err = e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 100, ScreenState: add.ScreenState, A1Code: "€"})
	require.Equal(t, codes.InvalidArgument, code(t, err))

	// pemp range, tampered state, other employee's state, bad page token.
	for _, bad := range []int32{0, 100000} {
		_, err = e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: bad})
		require.Equal(t, codes.InvalidArgument, code(t, err))
	}
	_, err = e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 100, ScreenState: s.ScreenState + "x"})
	require.Equal(t, codes.InvalidArgument, code(t, err))
	_, err = e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 200, ScreenState: s.ScreenState})
	require.Equal(t, codes.InvalidArgument, code(t, err))
	_, err = e.screen.Sflrec(ctx, &pb.Nw510RSflrecRequest{Pemp: 100, ScreenState: s.ScreenState, PageToken: "garbage"})
	require.Equal(t, codes.InvalidArgument, code(t, err))
	tok200 := e.firstScreen(t, 200).PageToken
	_, err = e.screen.Sflrec(ctx, &pb.Nw510RSflrecRequest{Pemp: 100, ScreenState: s.ScreenState, PageToken: tok200})
	require.Equal(t, codes.InvalidArgument, code(t, err))
	// more rows than the page holds
	_, err = e.screen.Sflrec(ctx, &pb.Nw510RSflrecRequest{Pemp: 100, ScreenState: s.ScreenState, PageToken: s.PageToken,
		Rows: make([]*pb.Nw510RSflrecRow, 4)})
	require.Equal(t, codes.InvalidArgument, code(t, err))
}

func TestStaleListIsAConflict(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	s := e.firstScreen(t, 100)
	// The client's idea of row 1 is not the list's: another job changed it since.
	_, err := e.screen.Sflrec(context.Background(), &pb.Nw510RSflrecRequest{Pemp: 100, PageToken: s.PageToken,
		ScreenState: s.ScreenState, Rows: []*pb.Nw510RSflrecRow{{S1Opt: "4", S1Code: "48084"}}})
	require.Equal(t, codes.Aborted, code(t, err))
	require.Len(t, e.territories(t, "100"), 3)
}

func TestPageTokenPastTheEndShowsTheLastPage(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 14; i++ {
		e.seed(t, e.tables.Empter, "ETEMP#", "7", "ETTERR", "T"+string(rune('A'+i)))
	}
	s := e.firstScreen(t, 7)
	p1 := e.page(t, 7, s.PageToken, s.ScreenState)
	// Remove 13 rows from the database after the token was issued.
	for i := 1; i < 14; i++ {
		removed, err := e.repo.RemoveTerritory(context.Background(), 7, "T"+string(rune('A'+i)))
		require.NoError(t, err)
		require.True(t, removed)
	}
	p2 := e.page(t, 7, p1.NextPageToken, s.ScreenState)
	require.Len(t, p2.Rows, 1)
	require.Contains(t, p2.Message, "Roll up or down past the first or last record")
	require.True(t, p2.EndOfList)
}

func TestMOVELCarriesOverTheDescriptionTail(t *testing.T) {
	// S1DESC is one program field: MOVEL '*NOT ON FILE' replaces only its first 12
	// positions, so the tail of the previous row's description stays.
	e := newEnv(t)
	e.seed(t, e.tables.Codtbl, "CTTYPE", "TER", "CTCODE", "ALPHA", "CTDESC", "Alpha territory with a long description")
	e.seed(t, e.tables.Empter, "ETEMP#", "9", "ETTERR", "ALPHA")
	e.seed(t, e.tables.Empter, "ETEMP#", "9", "ETTERR", "BRAVO")
	s := e.firstScreen(t, 9)
	p := e.page(t, 9, s.PageToken, s.ScreenState)
	alpha := "Alpha territory with a long description" + strings.Repeat(" ", 11)
	require.Len(t, alpha, 50)
	require.Equal(t, alpha, p.Rows[0].S1Desc)
	require.Equal(t, "*NOT ON FILE"+alpha[12:], p.Rows[1].S1Desc)
}

func TestDatabaseFailuresReachTheWireAsStatuses(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	ctx := context.Background()
	s := e.firstScreen(t, 100)

	e.fake.FailQuery("NWLIB.EMPTER", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err := e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 100, ScreenState: s.ScreenState})
	require.Equal(t, codes.Aborted, code(t, err))
	_, err = e.screen.Sflrec(ctx, &pb.Nw510RSflrecRequest{Pemp: 100, ScreenState: s.ScreenState, PageToken: s.PageToken})
	require.Equal(t, codes.Aborted, code(t, err))
	_, err = e.program.Nw510R(ctx, &pb.Nw510RRequest{Pemp: 100})
	require.Equal(t, codes.Aborted, code(t, err))

	e.fake.FailQuery("NWLIB.EMPTER", db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
	_, err = e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 100, ScreenState: s.ScreenState})
	require.Equal(t, codes.Internal, code(t, err))
	require.NotContains(t, err.Error(), "58004")

	e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err = e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 100})
	require.Equal(t, codes.Aborted, code(t, err))

	e.fake.FailQuery("NWLIB.CODTBL", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err = e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 200})
	require.Equal(t, codes.Aborted, code(t, err))
}

func TestWriteFailureLeavesTheTerritory(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	ctx := context.Background()
	s := e.firstScreen(t, 200)
	add, err := e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 200, ScreenState: s.ScreenState, Key: cf06})
	require.NoError(t, err)
	e.fake.FailExec(db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err = e.screen.Addrec(ctx, &pb.Nw510RAddrecRequest{Pemp: 200, ScreenState: add.ScreenState, A1Code: "01581"})
	require.Equal(t, codes.Aborted, code(t, err))
	e.fake.FailExec(nil)
	require.Equal(t, []string{"01730"}, e.territories(t, "200"))
}

func TestDeadlineOnTheWire(t *testing.T) {
	e := newEnv(t)
	e.seedData(t)
	e.fake.SetLatency(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := e.screen.Sflctl(ctx, &pb.Nw510RSflctlRequest{Pemp: 100})
	require.Contains(t, []codes.Code{codes.DeadlineExceeded}, code(t, err))
}
