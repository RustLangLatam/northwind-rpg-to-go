package nw300r

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"milton_prism/core/services/nw300r/application"
	grpchandlers "milton_prism/core/services/nw300r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw300r/infrastructure/repositories"
	"milton_prism/core/services/nw300r/screens"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw300r/v1"
	"milton_prism/pkg/screenstate"
)

// env is the service over an in-memory Db2 (db2fake), reached through a real gRPC
// connection (bufconn), so every status code is asserted on the wire.
type env struct {
	t      *testing.T
	fake   *db2fake.Fake
	table  db2access.Table
	holder *svcruntime.Holder[*db2access.Store]
	scr    pb.Nw300RScreenClient
	svc    pb.Nw300RServiceClient
	ss     screenstate.Config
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
	tables, err := Tables(cfg.Library)
	if err != nil {
		t.Fatal(err)
	}
	table := tables[0]
	fake := db2fake.New()
	fake.Declare(table)
	fake.Journal(table.Qualified(), true)
	fake.ShuffleUnordered(7)
	ctx, cancel := context.WithCancel(context.Background())
	holder := &svcruntime.Holder[*db2access.Store]{}
	holder.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, tables...)
	}, 10*time.Millisecond)
	t.Cleanup(func() {
		cancel()
		_ = holder.Close(context.Background())
	})
	deadline := time.Now().Add(5 * time.Second)
	for holder.Ready(ctx) != nil {
		if time.Now().After(deadline) {
			t.Fatal("the store never opened")
		}
		time.Sleep(5 * time.Millisecond)
	}
	var key [32]byte
	for i := range key {
		key[i] = byte(i + 1)
	}
	ss, err := screenstate.New(key[:])
	if err != nil {
		t.Fatal(err)
	}
	repo := repositories.NewDb2SupplierRepository(holder, table, cfg.CommitMode)
	svc, err := application.NewService(repo, screens.Descriptor)
	if err != nil {
		t.Fatal(err)
	}
	h, err := grpchandlers.NewHandler(svc, ss, screens.Descriptor)
	if err != nil {
		t.Fatal(err)
	}
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	pb.RegisterNw300RServiceServer(srv, h)
	pb.RegisterNw300RScreenServer(srv, h)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	t.Setenv("NW300R_TEST_ADDR", "passthrough:///bufnet")
	conn, err := grpc.NewClient(os.Getenv("NW300R_TEST_ADDR"),
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &env{t: t, fake: fake, table: table, holder: holder, scr: pb.NewNw300RScreenClient(conn), svc: pb.NewNw300RServiceClient(conn), ss: ss}
}

func (e *env) ctx() context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	e.t.Cleanup(cancel)
	return ctx
}

// seed writes a supplier as another job would (outside the service).
func (e *env) seed(sup int, name, city, cnty, stat string) {
	e.t.Helper()
	st, err := e.table.Insert([]db2access.Assign{
		{Column: "SMSUP#", Value: strconv.Itoa(sup)}, {Column: "SMNAME", Value: name},
		{Column: "SMCITY", Value: city}, {Column: "SMCNTY", Value: cnty}, {Column: "SMSTAT", Value: stat}})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.fake.Seed(st); err != nil {
		e.t.Fatal(err)
	}
}

type rec struct{ sup, name, city, cnty, stat, phon string }

// all reads the whole file in key order.
func (e *env) all() []rec {
	e.t.Helper()
	var out []rec
	err := e.holder.Do(func(s *db2access.Store) error {
		rows, err := s.Query(e.ctx(), db2access.Select{Table: e.table, OrderBy: []db2access.Order{{Column: "SMSUP#"}}, Limit: 1000})
		if err != nil {
			return err
		}
		for _, r := range rows {
			sup, _ := r.Exact("SMSUP#")
			var x rec
			x.sup = sup.Text
			for c, d := range map[string]*string{"SMNAME": &x.name, "SMCITY": &x.city, "SMCNTY": &x.cnty, "SMSTAT": &x.stat, "SMPHON": &x.phon} {
				v, err := r.Text(c)
				if err != nil {
					return err
				}
				*d = trimRight(v)
			}
			out = append(out, x)
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func trimRight(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	return s
}

// other changes a record as a second job would.
func (e *env) otherJobSets(sup int, col, val string) {
	e.t.Helper()
	st, err := e.table.Update([]db2access.Assign{{Column: col, Value: val}}, []db2access.Cond{{Column: "SMSUP#", Op: db2access.Eq, Value: strconv.Itoa(sup)}})
	if err != nil {
		e.t.Fatal(err)
	}
	err = e.holder.Do(func(s *db2access.Store) error {
		return s.InTx(e.ctx(), func(tx *db2access.Tx) error { _, err := tx.Exec(e.ctx(), st); return err })
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) otherJobDeletes(sup int) {
	e.t.Helper()
	st, err := e.table.Delete([]db2access.Cond{{Column: "SMSUP#", Op: db2access.Eq, Value: strconv.Itoa(sup)}})
	if err != nil {
		e.t.Fatal(err)
	}
	err = e.holder.Do(func(s *db2access.Store) error {
		return s.InTx(e.ctx(), func(tx *db2access.Tx) error { _, err := tx.Exec(e.ctx(), st); return err })
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func wantCode(t *testing.T, err error, want codes.Code) {
	t.Helper()
	if got := status.Code(err); got != want {
		t.Fatalf("status %v, want %v (%v)", got, want, err)
	}
}

// start runs the program: the first call, with no state.
func (e *env) start() *pb.Nw300RSflctlResponse {
	e.t.Helper()
	r, err := e.scr.Sflctl(e.ctx(), &pb.Nw300RSflctlRequest{})
	if err != nil {
		e.t.Fatal(err)
	}
	if r.GetNext() != "SFLCTL" || r.GetPageToken() == "" {
		e.t.Fatalf("start: next %q token %q", r.GetNext(), r.GetPageToken())
	}
	return r
}

func (e *env) page(token, state string) *pb.Nw300RSflrecResponse {
	e.t.Helper()
	r, err := e.scr.Sflrec(e.ctx(), &pb.Nw300RSflrecRequest{PageToken: token, ScreenState: state})
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

// choose sends the page with the options typed on the suppliers named.
func (e *env) choose(token, state string, key pb.Nw300RKey, opts map[int64]string, page []*pb.Nw300RSflrecRow) (*pb.Nw300RSflrecResponse, error) {
	rows := make([]*pb.Nw300RSflrecRow, len(page))
	for i, p := range page {
		rows[i] = &pb.Nw300RSflrecRow{S1Opt: opts[p.GetS1Sup()], S1Sup: p.GetS1Sup(), S1Name: p.GetS1Name()}
	}
	return e.scr.Sflrec(e.ctx(), &pb.Nw300RSflrecRequest{Rows: rows, PageToken: token, ScreenState: state, Key: key})
}

func (e *env) tamper(state string) string {
	b := []byte(state)
	if b[10] == 'A' {
		b[10] = 'B'
	} else {
		b[10] = 'A'
	}
	return string(b)
}

func dbError(state string, code int) error {
	return db2fake.DBError{SQLSTATE: state, SQLCODE: code}
}
