package nw700r_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	nw700r "milton_prism/core/services/nw700r"
	"milton_prism/core/services/nw700r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	nw700rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw700r/v1"
)

type tokenClaims struct {
	jwt.RegisteredClaims
	GrantType string `json:"grant_type"`
}

type dialConfig struct{ Addr string }

type wireRig struct {
	client nw700rv1.Nw700RServiceClient
	fake   *db2fake.Fake
	table  db2access.Table
	outDir string
	token  string
	ready  func(context.Context) error
}

func (w *wireRig) seed(t *testing.T, number, name, city, country string) {
	t.Helper()
	ins, err := w.table.Insert([]db2access.Assign{{Column: "CMCUST", Value: number}, {Column: "CMNAME", Value: name},
		{Column: "CMCITY", Value: city}, {Column: "CMCNTY", Value: country}})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.fake.Seed(ins); err != nil {
		t.Fatal(err)
	}
}

func (w *wireRig) call(ctx context.Context, withToken bool) (*nw700rv1.Nw700RResponse, error) {
	if withToken {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+w.token)
	}
	return w.client.Nw700R(ctx, &nw700rv1.Nw700RRequest{})
}

func newWireRig(t *testing.T, connect bool, extra map[string]string) *wireRig {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	env := map[string]string{
		"DB2_HOST": "ibmi.example", "DB2_LIBRARY": "NWLIB", "DB2_USER": "NWUSER", "DB2_PASSWORD": "pw-for-tests",
		"DB2_COMMIT_MODE": "*NONE", "DB2_CCSID": "37",
		"GRPC_ALLOW_PLAINTEXT": "true", "GRPC_AUTH_MODE": "token", "AUTH_TOKEN_PUBLIC_KEY": hex.EncodeToString(pub),
		"AUTH_TOKEN_ISSUER": "prism", "AUTH_TOKEN_AUDIENCE": "nw700r", "SERVICE_TIME_ZONE": "America/New_York",
	}
	for k, v := range extra {
		env[k] = v
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
	cfg, err := svcruntime.ConfigFromEnv("nw700r", os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	clock, err := svcruntime.ClockFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	table, err := repositories.CusmstTable(dbCfg.Library)
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(table)
	fake.ShuffleUnordered(3)
	holder := &svcruntime.Holder[*db2access.Store]{}
	if connect {
		holder.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
			return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, dbCfg)
		}, 10*time.Millisecond)
		t.Cleanup(func() { _ = holder.Close(context.Background()) })
		deadline := time.After(5 * time.Second)
		for holder.Ready(context.Background()) != nil {
			select {
			case <-deadline:
				t.Fatal("store did not connect")
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	ready, err := nw700r.BuildNw700rServer(nw700r.Deps{Store: holder, Table: table, JobCCSID: dbCfg.CCSID,
		OutputDir: outDir, Clock: clock}, srv.GRPC(), srv.Registry())
	if err != nil {
		t.Fatal(err)
	}
	lis := bufconn.Listen(1 << 20)
	go func() { _ = srv.GRPC().Serve(lis) }()
	t.Cleanup(srv.GRPC().Stop)
	dial := dialConfig{Addr: "passthrough:///bufnet"}
	conn, err := grpc.NewClient(dial.Addr,
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	tok, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, tokenClaims{
		GrantType: "access",
		RegisteredClaims: jwt.RegisteredClaims{Issuer: "prism", Audience: jwt.ClaimStrings{"nw700r"},
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))},
	}).SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	return &wireRig{client: nw700rv1.NewNw700RServiceClient(conn), fake: fake, table: table, outDir: outDir, token: tok, ready: ready}
}

func TestNw700RWritesTheReportAndAnswersOK(t *testing.T) {
	w := newWireRig(t, true, nil)
	w.seed(t, "00002", "Second", "Lima", "Peru")
	w.seed(t, "00001", "First", "Lima", "Peru")
	w.seed(t, "00003", "Third", "Quito", "Ecuador")
	resp, err := w.call(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetStatus() != "COMPLETED customers=3 lines=15" {
		t.Fatalf("status %q", resp.GetStatus())
	}
	files, _ := filepath.Glob(filepath.Join(w.outDir, "NW700R_*.txt"))
	if len(files) != 1 {
		t.Fatalf("files %v", files)
	}
	body, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	if len(lines) != 15 || !strings.Contains(lines[0], "NORTHWIND TRADERS") || !strings.Contains(lines[4], "00003") ||
		!strings.Contains(lines[14], "TOTAL CUSTOMERS") {
		t.Fatalf("report %q", lines)
	}
	if err := w.ready(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestNw700RStatusCodesOnTheWire(t *testing.T) {
	t.Run("no token is Unauthenticated", func(t *testing.T) {
		w := newWireRig(t, true, nil)
		if _, err := w.call(context.Background(), false); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("store not connected is Unavailable", func(t *testing.T) {
		w := newWireRig(t, false, nil)
		if _, err := w.call(context.Background(), true); status.Code(err) != codes.Unavailable {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("lock timeout is Unavailable", func(t *testing.T) {
		w := newWireRig(t, true, nil)
		w.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
		if _, err := w.call(context.Background(), true); status.Code(err) != codes.Unavailable {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("other database error is Internal with a constant message", func(t *testing.T) {
		w := newWireRig(t, true, nil)
		w.fake.FailQuery("NWLIB.CUSMST", db2fake.DBError{SQLSTATE: "42501", SQLCODE: -551})
		_, err := w.call(context.Background(), true)
		if status.Code(err) != codes.Internal || strings.Contains(status.Convert(err).Message(), "551") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("row cap is ResourceExhausted", func(t *testing.T) {
		w := newWireRig(t, true, map[string]string{"DB2_MAX_ROWS": "1"})
		w.seed(t, "00001", "A", "B", "C")
		w.seed(t, "00002", "A", "B", "C")
		if _, err := w.call(context.Background(), true); status.Code(err) != codes.ResourceExhausted {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("unwritable output is Unavailable", func(t *testing.T) {
		w := newWireRig(t, true, nil)
		if err := os.RemoveAll(w.outDir); err != nil {
			t.Fatal(err)
		}
		if _, err := w.call(context.Background(), true); status.Code(err) != codes.Unavailable {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("deadline is DeadlineExceeded", func(t *testing.T) {
		w := newWireRig(t, true, nil)
		w.seed(t, "00001", "A", "B", "C")
		w.fake.SetLatency(2 * time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if _, err := w.call(ctx, true); status.Code(err) != codes.DeadlineExceeded {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("canceled call is Canceled", func(t *testing.T) {
		w := newWireRig(t, true, nil)
		w.seed(t, "00001", "A", "B", "C")
		w.fake.SetLatency(2 * time.Second)
		ctx, cancel := context.WithCancel(context.Background())
		go func() { time.Sleep(100 * time.Millisecond); cancel() }()
		if _, err := w.call(ctx, true); status.Code(err) != codes.Canceled {
			t.Fatalf("err %v", err)
		}
	})
}

func TestBuildFailsWithoutOutputDirectory(t *testing.T) {
	holder := &svcruntime.Holder[*db2access.Store]{}
	table, err := repositories.CusmstTable("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GRPC_ALLOW_PLAINTEXT", "true")
	t.Setenv("GRPC_AUTH_MODE", "token")
	t.Setenv("AUTH_TOKEN_PUBLIC_KEY", strings.Repeat("ab", 32))
	t.Setenv("AUTH_TOKEN_AUDIENCE", "nw700r")
	cfg, err := svcruntime.ConfigFromEnv("nw700r", os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.GRPC().Stop)
	if _, err := nw700r.BuildNw700rServer(nw700r.Deps{Store: holder, Table: table, JobCCSID: 37}, srv.GRPC(), srv.Registry()); err == nil {
		t.Fatal("built without an output directory")
	}
}
