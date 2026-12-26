package nw100r_test

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"milton_prism/core/services/nw100r/application"
	"milton_prism/core/services/nw100r/domain"
	grpchandlers "milton_prism/core/services/nw100r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw100r/infrastructure/repositories"
	"milton_prism/core/services/nw100r/screens"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw100r/v1"
	"milton_prism/pkg/screenstate"
)

type stubUser struct{}

func (stubUser) JobUser(context.Context) string { return "TESTUSER" }

// env is the whole service over the db2 fake, reached through a real gRPC connection.
type env struct {
	t      *testing.T
	fake   *db2fake.Fake
	table  db2access.Table
	repo   *repositories.DB2CustomerRepository
	hold   *svcruntime.Holder[*db2access.Store]
	cfg    db2access.Config
	screen pb.Nw100RScreenClient
	prog   pb.Nw100RServiceClient
	now    time.Time
}

func newEnv(t *testing.T, mode string) *env {
	t.Helper()
	t.Setenv("DB2_HOST", "ibmi.example")
	t.Setenv("DB2_LIBRARY", "NWLIB")
	t.Setenv("DB2_USER", "NWUSER")
	t.Setenv("DB2_PASSWORD", "pw-for-tests")
	t.Setenv("DB2_COMMIT_MODE", mode)
	t.Setenv("DB2_CCSID", "273")
	cfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	table, err := repositories.NewCusmstTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.ShuffleUnordered(11)
	if cfg.CommitMode.Transactional() {
		fake.Journal(table.Qualified(), true)
	}
	hold := &svcruntime.Holder[*db2access.Store]{}
	hold.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, table)
	}, time.Millisecond)
	t.Cleanup(func() { _ = hold.Close(context.Background()) })
	for i := 0; hold.Ready(context.Background()) != nil; i++ {
		if i > 400 {
			t.Fatal("the fake store did not connect")
		}
		time.Sleep(5 * time.Millisecond)
	}
	e := &env{t: t, fake: fake, table: table, hold: hold, cfg: cfg,
		now: time.Date(2024, 3, 5, 10, 0, 0, 0, time.FixedZone("test", 0))}
	e.repo = repositories.NewDB2CustomerRepository(hold, table, cfg.CommitMode)

	key := make([]byte, screenstate.MinKeyLen)
	for i := range key {
		key[i] = byte(i + 1)
	}
	ss, err := screenstate.New(key)
	if err != nil {
		t.Fatal(err)
	}
	clock := svcruntime.NewClock(time.FixedZone("test", 0), func() time.Time { return e.now })
	svc, err := application.New(e.repo, stubUser{}, clock, ss, screens.Descriptor)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := grpchandlers.NewScreenHandler(svc, screens.Descriptor, grpchandlers.NewCallCounter())
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	pb.RegisterNw100RScreenServer(srv, sh)
	pb.RegisterNw100RServiceServer(srv, grpchandlers.NewProgramHandler(svc))
	lis := bufconn.Listen(1 << 20)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	t.Setenv("NW100R_TEST_GRPC_ADDR", "passthrough:///bufnet")
	conn, err := grpc.NewClient(os.Getenv("NW100R_TEST_GRPC_ADDR"),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	e.screen, e.prog = pb.NewNw100RScreenClient(conn), pb.NewNw100RServiceClient(conn)
	return e
}

// seed stores a customer straight into the fake. Dates are MMDDYY numbers.
func (e *env) seed(c domain.Customer, crdt, chdt string) {
	e.t.Helper()
	var err error
	if c.CrDt, err = domain.ParseDate(crdt); err != nil {
		e.t.Fatal(err)
	}
	if c.ChDt, err = domain.ParseDate(chdt); err != nil {
		e.t.Fatal(err)
	}
	st, err := e.table.Insert([]db2access.Assign{
		{Column: "CMCUST", Value: c.Cust}, {Column: "CMNAME", Value: c.Name}, {Column: "CMCONT", Value: c.Cont},
		{Column: "CMTITL", Value: c.Titl}, {Column: "CMADDR", Value: c.Addr}, {Column: "CMCITY", Value: c.City},
		{Column: "CMREGN", Value: c.Regn}, {Column: "CMPOST", Value: c.Post}, {Column: "CMCNTY", Value: c.Cnty},
		{Column: "CMPHON", Value: c.Phon}, {Column: "CMFAX", Value: c.Fax}, {Column: "CMSTAT", Value: c.Stat},
		{Column: "CMCRDT", Value: c.CrDt}, {Column: "CMCHDT", Value: c.ChDt}, {Column: "CMCHUS", Value: c.ChUs},
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.fake.Seed(st); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) seedSimple(id, name, city, country string) {
	e.t.Helper()
	e.seed(domain.Customer{Cust: id, Name: name, City: city, Cnty: country, Cont: "Contact " + id, Phon: "030-1", ChUs: "OLDUSER"}, "10199", "20299")
}

// stored reads the customer back from the file.
func (e *env) stored(id string) (domain.Customer, bool) {
	e.t.Helper()
	c, ok, err := e.repo.Get(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return c, ok
}

// otherJob changes the file the way another job would, with the screen of this one still up.
func (e *env) otherJob(read, next domain.Customer) {
	e.t.Helper()
	ok, err := e.repo.UpdateIfUnchanged(context.Background(), read, next)
	if err != nil || !ok {
		e.t.Fatalf("other job: %v %v", ok, err)
	}
}

// client is a display station: it keeps the screen_state and the *LDA between calls.
type client struct {
	e     *env
	state string
	lda   string
	page  string
}

func (e *env) client() *client { return &client{e: e} }

func (c *client) ctx() context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	c.e.t.Cleanup(cancel)
	return ctx
}

func (c *client) sflctl(key pb.Nw100RKey, c1pos string) (*pb.Nw100RSflctlResponse, error) {
	r, err := c.e.screen.Sflctl(c.ctx(), &pb.Nw100RSflctlRequest{Key: key, C1Pos: c1pos, Lda: c.lda, ScreenState: c.state})
	if err == nil {
		c.take(r.GetScreenState(), r.GetReturnLda())
		if r.GetPageToken() != "" {
			c.page = r.GetPageToken()
		}
	}
	return r, err
}

func (c *client) take(state, lda string) { c.state, c.lda = state, lda }

// start is the first call: empty state.
func (c *client) start() *pb.Nw100RSflctlResponse {
	c.e.t.Helper()
	r, err := c.sflctl(pb.Nw100RKey_NW100R_KEY_ENTER, "")
	if err != nil {
		c.e.t.Fatal(err)
	}
	return r
}

func (c *client) rows(token string) (*pb.Nw100RSflrecResponse, error) {
	return c.e.screen.Sflrec(c.ctx(), &pb.Nw100RSflrecRequest{PageToken: token, Lda: c.lda, ScreenState: c.state})
}

// option types opt on the row of cust and presses key.
func (c *client) option(key pb.Nw100RKey, opts map[string]string) (*pb.Nw100RSflrecResponse, error) {
	var rows []*pb.Nw100RSflrecRow
	for _, id := range sortedKeys(opts) {
		rows = append(rows, &pb.Nw100RSflrecRow{S1Opt: opts[id], S1Cust: id})
	}
	r, err := c.e.screen.Sflrec(c.ctx(), &pb.Nw100RSflrecRequest{Key: key, Rows: rows, PageToken: c.page, Lda: c.lda, ScreenState: c.state})
	if err == nil {
		c.take(r.GetScreenState(), r.GetReturnLda())
		if s := r.GetShown().GetSflctl(); s != nil {
			c.page = s.GetPageToken()
		}
	}
	return r, err
}

func sortedKeys(m map[string]string) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	for i := 1; i < len(ks); i++ {
		for j := i; j > 0 && ks[j] < ks[j-1]; j-- {
			ks[j], ks[j-1] = ks[j-1], ks[j]
		}
	}
	return ks
}

func (c *client) dtlrec(key pb.Nw100RKey, f map[string]string) (*pb.Nw100RDtlrecResponse, error) {
	r, err := c.e.screen.Dtlrec(c.ctx(), &pb.Nw100RDtlrecRequest{Key: key, Lda: c.lda, ScreenState: c.state,
		D1Cust: f["cust"], D1Name: f["name"], D1Cont: f["cont"], D1Titl: f["titl"], D1Addr: f["addr"], D1City: f["city"],
		D1Regn: f["regn"], D1Post: f["post"], D1Cnty: f["cnty"], D1Phon: f["phon"], D1Fax: f["fax"]})
	if err == nil {
		c.take(r.GetScreenState(), r.GetReturnLda())
		if s := r.GetShown().GetSflctl(); s != nil {
			c.page = s.GetPageToken()
		}
	}
	return r, err
}

func (c *client) dltrec(key pb.Nw100RKey, conf string) (*pb.Nw100RDltrecResponse, error) {
	r, err := c.e.screen.Dltrec(c.ctx(), &pb.Nw100RDltrecRequest{Key: key, D2Conf: conf, Lda: c.lda, ScreenState: c.state})
	if err == nil {
		c.take(r.GetScreenState(), r.GetReturnLda())
		if s := r.GetShown().GetSflctl(); s != nil {
			c.page = s.GetPageToken()
		}
	}
	return r, err
}

func (c *client) resume(returned *pb.Nw100RCall) (*pb.Nw100RResumeResponse, error) {
	r, err := c.e.screen.Resume(c.ctx(), &pb.Nw100RResumeRequest{ScreenState: c.state, Lda: c.lda, Returned: returned})
	if err == nil {
		c.take(r.GetScreenState(), r.GetReturnLda())
		if s := r.GetShown().GetSflctl(); s != nil {
			c.page = s.GetPageToken()
		}
	}
	return r, err
}

func code(err error) string { return status.Code(err).String() }

func itoa(n int) string { return strconv.Itoa(n) }

// pageNames is the names of the rows of the page the token shows.
func (c *client) pageNames(token string) []string {
	c.e.t.Helper()
	r, err := c.rows(token)
	if err != nil {
		c.e.t.Fatal(err)
	}
	var out []string
	for _, row := range r.GetRows() {
		out = append(out, row.GetS1Name())
	}
	return out
}

func dbError(state string) error { return db2fake.DBError{SQLSTATE: state, SQLCODE: -30080} }

func dbError23505() error { return db2fake.DBError{SQLSTATE: "23505", SQLCODE: -803} }

// deleteRow is another job deleting the record.
func (e *env) deleteRow(id string) {
	e.t.Helper()
	st, err := e.table.Delete([]db2access.Cond{{Column: "CMCUST", Op: db2access.Eq, Value: id}})
	if err != nil {
		e.t.Fatal(err)
	}
	err = e.hold.Do(func(s *db2access.Store) error {
		if !e.cfg.CommitMode.Transactional() {
			_, err := s.Exec(context.Background(), st)
			return err
		}
		return s.InTx(context.Background(), func(tx *db2access.Tx) error {
			_, err := tx.Exec(context.Background(), st)
			return err
		})
	})
	if err != nil {
		e.t.Fatal(err)
	}
}
