package grpchandlers_test

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"milton_prism/core/services/nw190r"
	"milton_prism/core/services/nw190r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	nw190rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw190r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

type fixture struct {
	fake   *db2fake.Fake
	table  db2access.Table
	screen nw190rv1.Nw190RScreenClient
	prog   nw190rv1.Nw190RServiceClient
	state  screenstate.Config
}

var testKey = []byte("0123456789abcdef0123456789abcdef")

func newFixture(t *testing.T) *fixture {
	t.Helper()
	table, err := repositories.NewCustomerTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.ShuffleUnordered(11)
	cfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER",
		Password: "pw-for-tests", CommitMode: db2access.CommitNone, CCSID: 273}
	holder := &svcruntime.Holder[*db2access.Store]{}
	holder.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg)
	}, 10*time.Millisecond)
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	for deadline := time.Now().Add(5 * time.Second); holder.Ready(context.Background()) != nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("store did not connect")
		}
	}
	state, err := screenstate.New(testKey)
	if err != nil {
		t.Fatal(err)
	}
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	if err := nw190r.Build(srv, repositories.NewDb2CustomerRepository(holder, table), state); err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &fixture{fake: fake, table: table, state: state,
		screen: nw190rv1.NewNw190RScreenClient(conn), prog: nw190rv1.NewNw190RServiceClient(conn)}
}

func (f *fixture) seed(t *testing.T, cust, name string) {
	t.Helper()
	ins, err := f.table.Insert([]db2access.Assign{{Column: "CMCUST", Value: cust}, {Column: "CMNAME", Value: name}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.fake.Seed(ins); err != nil {
		t.Fatal(err)
	}
}

// seedN seeds n customers N0001.. named by their number, so name order is key order.
func (f *fixture) seedN(t *testing.T, n int) {
	t.Helper()
	for i := n; i >= 1; i-- { // out of order on purpose
		f.seed(t, fmt.Sprintf("N%04d", i), fmt.Sprintf("Company %04d", i))
	}
	f.seed(t, "ZZZZZ", "Zulu Other") // another key range
}

func code(err error) codes.Code { return status.Code(err) }

func (f *fixture) start(t *testing.T) *nw190rv1.Nw190RW1CtlResponse {
	t.Helper()
	r, err := f.screen.W1Ctl(context.Background(), &nw190rv1.Nw190RW1CtlRequest{Pkey: "AB"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestW1ctl_FirstCallLoadsAndShowsTheControlFormat(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 25)
	// The first call is the program starting: its key and fields are not read.
	r, err := f.screen.W1Ctl(context.Background(), &nw190rv1.Nw190RW1CtlRequest{
		Key: nw190rv1.Nw190RKey_NW190R_KEY_CF12, W1Pos: "ignored", Pkey: "waytoolongforpkey"})
	if err != nil {
		t.Fatal(err)
	}
	if r.GetNext() != "W1CTL" || r.GetStatus() != "OK" || r.GetW1Pos() != strings.Repeat(" ", 20) {
		t.Fatalf("response %v", r)
	}
	if !r.GetInd_31() || !r.GetInd_32() || r.GetInd_33() || !r.GetInd_34() {
		t.Fatalf("indicators 31..34 = %v %v %v %v", r.GetInd_31(), r.GetInd_32(), r.GetInd_33(), r.GetInd_34())
	}
	if r.GetPageToken() == "" || r.GetScreenState() == "" || r.GetReturnPkey() != "" || r.GetShown() != nil {
		t.Fatalf("response %v", r)
	}
}

func TestW1ctl_EmptyFileShowsNoSubfile(t *testing.T) {
	f := newFixture(t)
	r := f.start(t)
	if r.GetInd_31() || !r.GetInd_32() || !r.GetInd_34() {
		t.Fatalf("indicators %v %v %v", r.GetInd_31(), r.GetInd_32(), r.GetInd_34())
	}
	p, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{PageToken: r.GetPageToken(), ScreenState: r.GetScreenState()})
	if err != nil || len(p.GetRows()) != 0 || !p.GetEndOfList() || p.GetNextPageToken() != "" {
		t.Fatalf("page %v %v", p, err)
	}
}

func TestW1sfl_PagesOfTenInNameOrder(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 25)
	c := f.start(t)
	tok, state := c.GetPageToken(), c.GetScreenState()
	var keys []string
	pages := 0
	for tok != "" {
		p, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{PageToken: tok, ScreenState: state, Pkey: "AB"})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		if p.GetPageSize() != 10 || p.GetNext() != "W1CTL" || p.GetShown() != nil {
			t.Fatalf("page %v", p)
		}
		for _, r := range p.GetRows() {
			if r.GetW1Opt() != " " || len(r.GetW1Key()) != 5 || len(r.GetW1Name()) != 36 {
				t.Fatalf("row %q", r)
			}
			keys = append(keys, r.GetW1Key())
		}
		if (p.GetNextPageToken() == "") != p.GetEndOfList() {
			t.Fatalf("end_of_list %v with token %q", p.GetEndOfList(), p.GetNextPageToken())
		}
		tok = p.GetNextPageToken()
		state = p.GetScreenState()
	}
	if pages != 3 || len(keys) != 26 || keys[0] != "N0001" || keys[24] != "N0025" || keys[25] != "ZZZZZ" {
		t.Fatalf("pages %d keys %v", pages, keys)
	}
}

func TestW1sfl_SubfileHoldsAtMostThreeHundredRows(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 305)
	c := f.start(t)
	tok, n := c.GetPageToken(), 0
	for tok != "" {
		p, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{PageToken: tok, ScreenState: c.GetScreenState()})
		if err != nil {
			t.Fatal(err)
		}
		n += len(p.GetRows())
		tok = p.GetNextPageToken()
	}
	if n != 300 {
		t.Fatalf("rows %d", n)
	}
}

func TestW1ctl_RepositionReloadsFromTheNewPosition(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 25)
	c := f.start(t)
	// Lower case typed in W1POS is upper-cased by the display station.
	r, err := f.screen.W1Ctl(context.Background(), &nw190rv1.Nw190RW1CtlRequest{W1Pos: "Zulu", Pkey: "AB", ScreenState: c.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	if r.GetNext() != "W1CTL" || strings.TrimRight(r.GetW1Pos(), " ") != "ZULU" {
		t.Fatalf("response %v", r)
	}
	p, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{PageToken: r.GetPageToken(), ScreenState: r.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	// Mixed case names are before "ZULU" in EBCDIC (lower case first), so the start
	// position "ZULU" finds nothing at or after it, as the host's SETLL would.
	if len(p.GetRows()) != 0 {
		t.Fatalf("rows %v", p.GetRows())
	}
	r2, err := f.screen.W1Ctl(context.Background(), &nw190rv1.Nw190RW1CtlRequest{W1Pos: "Company 0020", Pkey: "AB", ScreenState: r.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	p, err = f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{PageToken: r2.GetPageToken(), ScreenState: r2.GetScreenState()})
	// "COMPANY 0020" is upper case: after every "Company" name on the host, so only
	// the "Zulu Other" record (Z after C) is at or after the position.
	if err != nil || len(p.GetRows()) != 1 || p.GetRows()[0].GetW1Key() != "ZZZZZ" {
		t.Fatalf("rows %v %v", p.GetRows(), err)
	}
}

func TestW1ctl_RepositionAtAnExistingName(t *testing.T) {
	f := newFixture(t)
	f.seed(t, "A0001", "ALPHA")
	f.seed(t, "B0001", "BRAVO")
	f.seed(t, "C0001", "CHARLIE")
	c := f.start(t)
	r, err := f.screen.W1Ctl(context.Background(), &nw190rv1.Nw190RW1CtlRequest{W1Pos: "bra", ScreenState: c.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{PageToken: r.GetPageToken(), ScreenState: r.GetScreenState()})
	if err != nil || len(p.GetRows()) != 2 || p.GetRows()[0].GetW1Key() != "B0001" {
		t.Fatalf("rows %v %v", p.GetRows(), err)
	}
	// Same position again: no reload, the control format is shown again.
	r2, err := f.screen.W1Ctl(context.Background(), &nw190rv1.Nw190RW1CtlRequest{W1Pos: "BRA", ScreenState: r.GetScreenState()})
	if err != nil || r2.GetNext() != "W1CTL" || !r2.GetInd_31() {
		t.Fatalf("r2 %v %v", r2, err)
	}
}

func TestW1ctl_CF12ReturnsPkeyUnchanged(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 3)
	c := f.start(t)
	r, err := f.screen.W1Ctl(context.Background(), &nw190rv1.Nw190RW1CtlRequest{
		Key: nw190rv1.Nw190RKey_NW190R_KEY_CF12, Pkey: "AB", ScreenState: c.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	if r.GetNext() != "return" || r.GetReturnPkey() != "AB   " || r.GetScreenState() != "" {
		t.Fatalf("response %v", r)
	}
}

func TestW1sfl_OptionOneSelectsTheCustomer(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 25)
	c := f.start(t)
	p, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{PageToken: c.GetPageToken(), ScreenState: c.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{PageToken: p.GetNextPageToken(), ScreenState: p.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	row := p2.GetRows()[3] // N0014
	sel, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{
		PageToken: p.GetNextPageToken(), ScreenState: p2.GetScreenState(), Pkey: "AB",
		Rows: []*nw190rv1.Nw190RW1SflRow{{W1Opt: "1", W1Key: row.GetW1Key(), W1Name: row.GetW1Name()}}})
	if err != nil {
		t.Fatal(err)
	}
	if sel.GetNext() != "return" || sel.GetReturnPkey() != "N0014" {
		t.Fatalf("selection %v", sel)
	}
}

func TestW1sfl_FirstRowWithOptionOneWins(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 5)
	c := f.start(t)
	sel, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{
		PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*nw190rv1.Nw190RW1SflRow{{W1Opt: "1", W1Key: "N0004"}, {W1Opt: "1", W1Key: "N0002"}}})
	if err != nil || sel.GetReturnPkey() != "N0004" {
		t.Fatalf("selection %v %v", sel, err)
	}
}

func TestW1sfl_SelectedKeyComesFromTheFileNotTheRequest(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 5)
	c := f.start(t)
	_, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{
		PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*nw190rv1.Nw190RW1SflRow{{W1Opt: "1", W1Key: "HACKD"}}})
	if code(err) != codes.InvalidArgument {
		t.Fatalf("got %v", err)
	}
}

func TestW1sfl_OptionOutsideValuesIsRefusedWithTheState(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 5)
	c := f.start(t)
	_, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{
		PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*nw190rv1.Nw190RW1SflRow{{W1Opt: "2", W1Key: "N0001"}}})
	if code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "Value entered for field is not valid.") {
		t.Fatalf("got %v", err)
	}
	field, state, ok := screengrpc.StateOf(err)
	if !ok || field != "w1opt" || state == "" {
		t.Fatalf("refusal detail %q %q %v", field, state, ok)
	}
	// F12 after the refusal still ends the program with PKEY unchanged.
	r, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{
		Key: nw190rv1.Nw190RKey_NW190R_KEY_CF12, PageToken: c.GetPageToken(), ScreenState: state, Pkey: "XY"})
	if err != nil || r.GetNext() != "return" || r.GetReturnPkey() != "XY   " {
		t.Fatalf("f12 %v %v", r, err)
	}
}

func TestW1sfl_EnterWithoutAnOptionShowsTheControlFormatAgain(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 5)
	c := f.start(t)
	r, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{
		PageToken: c.GetPageToken(), ScreenState: c.GetScreenState(),
		Rows: []*nw190rv1.Nw190RW1SflRow{{W1Opt: " ", W1Key: "N0001"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.GetNext() != "W1CTL" || r.GetShown().GetW1Ctl() == nil || !r.GetShown().GetW1Ctl().GetInd_31() || r.GetReturnPkey() != "" {
		t.Fatalf("response %v", r)
	}
	if len(r.GetRows()) != 6 {
		t.Fatalf("rows %d", len(r.GetRows()))
	}
}

func TestW1sfl_FirstCallStartsTheProgram(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 12)
	r, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{
		Key: nw190rv1.Nw190RKey_NW190R_KEY_CF12, Rows: []*nw190rv1.Nw190RW1SflRow{{W1Opt: "1", W1Key: "N0001"}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.GetNext() != "W1CTL" || len(r.GetRows()) != 10 || r.GetShown().GetW1Ctl().GetPageToken() == "" || r.GetReturnPkey() != "" || r.GetScreenState() == "" {
		t.Fatalf("response %v", r)
	}
}

func TestW1sfl_PageRequestPastTheEndShowsTheLastPageWithTheRollMessage(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 14)
	c := f.start(t)
	tok, err := screenstate.Seal(f.state, struct {
		Kind   string `json:"k"`
		Pos    string `json:"p"`
		Offset int    `json:"o"`
	}{"nw190r.w1sfl.page", strings.Repeat(" ", 20), 200})
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.screen.W1Sfl(context.Background(), &nw190rv1.Nw190RW1SflRequest{PageToken: tok, ScreenState: c.GetScreenState()})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.GetRows()) != 5 || !p.GetEndOfList() || !strings.HasPrefix(p.GetMessage(), "Roll up or down past the first or last record") {
		t.Fatalf("page %v", p)
	}
}

func TestInvalidRequests(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 3)
	c := f.start(t)
	tampered := c.GetScreenState()[:len(c.GetScreenState())-2] + "xx"
	ctx := context.Background()
	ctl := func(r *nw190rv1.Nw190RW1CtlRequest) error { _, err := f.screen.W1Ctl(ctx, r); return err }
	sfl := func(r *nw190rv1.Nw190RW1SflRequest) error { _, err := f.screen.W1Sfl(ctx, r); return err }
	row := func(opt, key, name string) []*nw190rv1.Nw190RW1SflRow {
		return []*nw190rv1.Nw190RW1SflRow{{W1Opt: opt, W1Key: key, W1Name: name}}
	}
	cases := []struct {
		name string
		err  error
	}{
		{"tampered state", ctl(&nw190rv1.Nw190RW1CtlRequest{ScreenState: tampered})},
		{"garbage state", ctl(&nw190rv1.Nw190RW1CtlRequest{ScreenState: "nope"})},
		{"w1pos over 20", ctl(&nw190rv1.Nw190RW1CtlRequest{ScreenState: c.GetScreenState(), W1Pos: strings.Repeat("A", 21)})},
		{"pkey over 5", ctl(&nw190rv1.Nw190RW1CtlRequest{ScreenState: c.GetScreenState(), Pkey: "ABCDEF"})},
		{"sfl tampered state", sfl(&nw190rv1.Nw190RW1SflRequest{ScreenState: tampered})},
		{"sfl bad token", sfl(&nw190rv1.Nw190RW1SflRequest{ScreenState: c.GetScreenState(), PageToken: "bad"})},
		{"sfl state as token", sfl(&nw190rv1.Nw190RW1SflRequest{ScreenState: c.GetScreenState(), PageToken: c.GetScreenState()})},
		{"sfl pkey over 5", sfl(&nw190rv1.Nw190RW1SflRequest{ScreenState: c.GetScreenState(), Pkey: "ABCDEF"})},
		{"sfl opt over 1", sfl(&nw190rv1.Nw190RW1SflRequest{ScreenState: c.GetScreenState(), Rows: row("11", "N0001", "")})},
		{"sfl key over 5", sfl(&nw190rv1.Nw190RW1SflRequest{ScreenState: c.GetScreenState(), Rows: row("1", "N00011", "")})},
		{"sfl name over 36", sfl(&nw190rv1.Nw190RW1SflRequest{ScreenState: c.GetScreenState(), Rows: row("1", "N0001", strings.Repeat("A", 37))})},
		{"program pkey over 5", func() error { _, err := f.prog.Nw190R(ctx, &nw190rv1.Nw190RRequest{Pkey: "ABCDEF"}); return err }()},
	}
	for _, c := range cases {
		if code(c.err) != codes.InvalidArgument {
			t.Errorf("%s: got %v", c.name, c.err)
		}
	}
	// A character the job CCSID cannot hold in the position is an invalid argument too.
	err := ctl(&nw190rv1.Nw190RW1CtlRequest{ScreenState: c.GetScreenState(), W1Pos: "€"})
	if code(err) != codes.InvalidArgument {
		t.Errorf("euro sign: got %v", err)
	}
}

func TestStoreFailuresAreUnavailableOnTheWire(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 3)
	c := f.start(t)
	f.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	ctx := context.Background()
	if _, err := f.screen.W1Ctl(ctx, &nw190rv1.Nw190RW1CtlRequest{}); code(err) != codes.Unavailable {
		t.Errorf("start: %v", err)
	}
	if _, err := f.screen.W1Ctl(ctx, &nw190rv1.Nw190RW1CtlRequest{ScreenState: c.GetScreenState(), W1Pos: "X"}); code(err) != codes.Unavailable {
		t.Errorf("reload: %v", err)
	}
	if _, err := f.screen.W1Sfl(ctx, &nw190rv1.Nw190RW1SflRequest{ScreenState: c.GetScreenState(), PageToken: c.GetPageToken()}); code(err) != codes.Unavailable {
		t.Errorf("page: %v", err)
	}
	if _, err := f.prog.Nw190R(ctx, &nw190rv1.Nw190RRequest{}); code(err) != codes.Unavailable {
		t.Errorf("program: %v", err)
	}
	f.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "42501", SQLCODE: -551})
	if _, err := f.screen.W1Ctl(ctx, &nw190rv1.Nw190RW1CtlRequest{}); code(err) != codes.Internal {
		t.Errorf("internal: %v", err)
	}
}

func TestNw190r_ProgramCallEchoesPkeyAfterTheLoad(t *testing.T) {
	f := newFixture(t)
	f.seedN(t, 3)
	r, err := f.prog.Nw190R(context.Background(), &nw190rv1.Nw190RRequest{Pkey: "AB"})
	if err != nil || r.GetStatus() != "OK" || r.GetPkey() != "AB   " {
		t.Fatalf("got %v %v", r, err)
	}
}

func TestDescribeScreen_ServesTheDescriptor(t *testing.T) {
	f := newFixture(t)
	d, err := f.screen.DescribeScreen(context.Background(), &nw190rv1.Nw190RDescribeScreenRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if d.GetProgram() != "NW190R" || len(d.GetFormats()) != 3 || d.GetFormats()[1].GetSflPage() != 10 || d.GetFormats()[1].GetSflSize() != 300 {
		t.Fatalf("descriptor %v", d)
	}
}
