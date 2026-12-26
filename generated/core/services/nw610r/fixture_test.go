package nw610r_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthgrpc "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"

	nw610r "milton_prism/core/services/nw610r"
	"milton_prism/core/services/nw610r/application"
	"milton_prism/core/services/nw610r/infrastructure/repositories"
	"milton_prism/core/services/nw610r/infrastructure/spool"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw610r/v1"
	"milton_prism/pkg/screenstate"
)

const lib = "NWLIB"

// env is the service over the Db2 fake behind the platform runtime, reached through a
// real gRPC connection.
type env struct {
	t      *testing.T
	fake   *db2fake.Fake
	tables repositories.Tables
	repo   *repositories.DB2
	svc    *application.Service
	holder *svcruntime.Holder[*db2access.Store]
	screen pb.Nw610RScreenClient
	prog   pb.Nw610RServiceClient
	conn   *grpc.ClientConn
	token  string
	out    string // PRINT_OUTPUT_DIR
	cfg    svcruntime.Config
	state  screenstate.Config
}

func (e *env) ctx() context.Context {
	return metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+e.token)
}

type opts struct {
	mode     string // DB2_COMMIT_MODE
	noSeed   bool
	noStore  bool // the store never connects
	noPrint  bool // PRINT_OUTPUT_DIR empty
	noCompny bool
}

func (e *env) insert(table db2access.Table, kv ...string) {
	e.t.Helper()
	var set []db2access.Assign
	for i := 0; i < len(kv); i += 2 {
		set = append(set, db2access.Assign{Column: kv[i], Value: kv[i+1]})
	}
	st, err := table.Insert(set)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.fake.Seed(st); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) order(ord, cust, odat, stat, total string) {
	e.insert(e.tables.Ordhdr, "OHORD#", ord, "OHCUST", cust, "OHODAT", odat, "OHRDAT", "1250801", "OHSDAT", "0",
		"OHSHPV", "2", "OHFRT", "12.50", "OHSNAM", "Ship "+cust, "OHSADR", "1 Main St", "OHSCTY", "Berlin",
		"OHSPST", "12209", "OHSCNT", "Germany", "OHTOTL", total, "OHSTAT", stat)
}

func (e *env) line(ord, lin, prd, qty, price, disc string) {
	e.insert(e.tables.Orddtl, "ODORD#", ord, "ODLIN#", lin, "ODPRD#", prd, "ODQTY", qty, "ODPRIC", price, "ODDISC", disc)
}

func (e *env) seed() {
	e.insert(e.tables.Cusmst, "CMCUST", "C0001", "CMNAME", "Alfreds Futterkiste")
	e.insert(e.tables.Cusmst, "CMCUST", "C0002", "CMNAME", "Ana Trujillo Emparedados y helados")
	e.insert(e.tables.Cusmst, "CMCUST", "PAGED", "CMNAME", "Paged Customer")
	e.insert(e.tables.Prdmst, "PMPRD#", "10", "PMNAME", "Chai Tea Leaves Premium Blend Extra")
	e.insert(e.tables.Prdmst, "PMPRD#", "12", "PMNAME", "Chang")
	// out of key order on purpose, with orders of other customers around them
	e.order("1003", "C0001", "0991231", "O", "55.50")
	e.order("1001", "C0001", "1250731", "O", "100.00")
	e.order("1004", "C0003", "1250102", "O", "7.00")
	e.order("1002", "C0002", "1240115", "S", "20.00")
	for i := 2014; i >= 2001; i-- {
		e.order(strconv.Itoa(i), "PAGED", "1250101", "O", "1.00")
	}
	e.line("1001", "2", "11", "2", "5.55", "0.00")
	e.line("1001", "1", "10", "3", "10.00", "0.10")
	e.line("1002", "1", "12", "9", "1.00", "0.00")
	e.line("1003", "1", "12", "1", "9.99", "0.50")
}

// newEnv builds the service over a fake, starts it behind svcruntime and connects.
func newEnv(t *testing.T, o opts) *env {
	t.Helper()
	if o.mode == "" {
		o.mode = "*NONE"
	}
	e := &env{t: t, fake: db2fake.New()}
	var err error
	if e.tables, err = repositories.NewTables(lib); err != nil {
		t.Fatal(err)
	}
	e.fake.Declare(e.tables.Cusmst, e.tables.Orddtl, e.tables.Ordhdr, e.tables.Prdmst)
	e.fake.ShuffleUnordered(7)
	if o.mode != "*NONE" {
		e.fake.Journal(e.tables.Ordhdr.Qualified(), true)
	}
	if !o.noCompny {
		if err := e.fake.DeclareCharDataArea(lib, "NWCOMP", 40, false, "ACME TRADING CO"); err != nil {
			t.Fatal(err)
		}
	}
	if !o.noSeed {
		e.seed()
	}

	t.Setenv("DB2_HOST", "ibmi.example")
	t.Setenv("DB2_LIBRARY", lib)
	t.Setenv("DB2_USER", "NWUSER")
	t.Setenv("DB2_PASSWORD", "pw-for-tests")
	t.Setenv("DB2_COMMIT_MODE", o.mode)
	t.Setenv("DB2_CCSID", "273")
	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	if e.state, err = screenstate.New(key); err != nil {
		t.Fatal(err)
	}

	e.holder = &svcruntime.Holder[*db2access.Store]{}
	if !o.noStore {
		e.holder.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
			return db2access.Open(ctx, ibmi.Driver{Connect: e.fake.ConnectFunc()}, dbCfg, e.tables.Written()...)
		}, 10*time.Millisecond)
		e.waitFor(func() bool { return e.holder.Ready(context.Background()) == nil })
	}
	e.repo = repositories.NewDB2(e.holder, dbCfg, e.tables)
	if !o.noPrint {
		e.out = t.TempDir()
	}
	if e.svc, err = nw610r.Build(e.repo, spool.NewFileWriter(e.out), e.state); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.holder.Close(context.Background()) })
	e.serve()
	return e
}

func (e *env) waitFor(cond func() bool) {
	e.t.Helper()
	for i := 0; i < 500; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("condition not reached")
}

// serve runs the platform runtime in token mode on a free loopback port pair.
func (e *env) serve() {
	e.t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		e.t.Fatal(err)
	}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{"grant_type": "access", "iss": "prism",
		"aud": "nw610r", "exp": time.Now().Add(time.Hour).Unix()}).SignedString(priv)
	if err != nil {
		e.t.Fatal(err)
	}
	e.token = tok
	base := 20000 + os.Getpid()%20000
	for attempt := 0; attempt < 40; attempt++ {
		port := base + 2*attempt
		e.t.Setenv("GRPC_HOST", "127.0.0.1")
		e.t.Setenv("GRPC_PORT", strconv.Itoa(port))
		e.t.Setenv("METRICS_HOST", "127.0.0.1")
		e.t.Setenv("METRICS_PORT", strconv.Itoa(port+1))
		e.t.Setenv("GRPC_ALLOW_PLAINTEXT", "true")
		e.t.Setenv("GRPC_AUTH_MODE", "token")
		e.t.Setenv("AUTH_TOKEN_PUBLIC_KEY", hex.EncodeToString(pub))
		e.t.Setenv("AUTH_TOKEN_ISSUER", "prism")
		e.t.Setenv("AUTH_TOKEN_AUDIENCE", "nw610r")
		cfg, err := svcruntime.ConfigFromEnv("nw610r", os.Getenv)
		if err != nil {
			e.t.Fatal(err)
		}
		srv, err := svcruntime.NewServer(cfg)
		if err != nil {
			e.t.Fatal(err)
		}
		srv.SetReadiness(e.svc.Ping)
		nw610r.Register(srv.GRPC(), e.svc)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- srv.Run(ctx) }()
		conn, err := grpc.NewClient(cfg.GRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			e.t.Fatal(err)
		}
		up := false
		for i := 0; i < 200 && !up; i++ {
			select {
			case <-done:
				i = 1000 // the port was taken: the next pair
			default:
				hctx, hcancel := context.WithTimeout(ctx, 200*time.Millisecond)
				_, herr := healthgrpc.NewHealthClient(conn).Check(hctx, &healthgrpc.HealthCheckRequest{})
				hcancel()
				if herr == nil {
					up = true
				} else {
					time.Sleep(10 * time.Millisecond)
				}
			}
		}
		select {
		case <-done:
			up = false
		default:
		}
		if !up {
			cancel()
			_ = conn.Close()
			continue
		}
		e.conn, e.cfg = conn, cfg
		e.screen, e.prog = pb.NewNw610RScreenClient(conn), pb.NewNw610RServiceClient(conn)
		e.t.Cleanup(func() {
			_ = conn.Close()
			cancel()
			<-done
		})
		return
	}
	e.t.Fatal("no free port for the test server")
}
