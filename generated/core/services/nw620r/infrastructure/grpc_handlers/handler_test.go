package grpchandlers_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"milton_prism/core/services/nw620r/application"
	"milton_prism/core/services/nw620r/infrastructure/db2"
	grpchandlers "milton_prism/core/services/nw620r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw620r/infrastructure/output"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	nw620rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw620r/v1"
)

type rig struct {
	client nw620rv1.Nw620RServiceClient
	fake   *db2fake.Fake
	tables db2.Tables
	dir    string
}

func newRig(t *testing.T, spool string) *rig {
	t.Helper()
	tables, err := db2.NewTables("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(tables.CUSMST, tables.ORDHDR, tables.ORDDTL, tables.PRDMST)
	fake.ShuffleUnordered(3)
	if err := fake.DeclareCharDataArea("NWLEGDTA", "NWCOMP", 40, false, "ACME TRADING"); err != nil {
		t.Fatal(err)
	}
	cfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER",
		Password: "pw-for-tests", CommitMode: db2access.CommitNone, CCSID: 273}
	h := &svcruntime.Holder[*db2access.Store]{}
	h.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg)
	}, 10*time.Millisecond)
	t.Cleanup(func() { _ = h.Close(context.Background()) })
	for tries := 0; h.Ready(context.Background()) != nil; tries++ {
		if tries > 1000 {
			t.Fatal("store did not connect")
		}
		time.Sleep(5 * time.Millisecond)
	}

	dir := spool
	if dir == "" {
		dir = t.TempDir()
	}
	repo := db2.NewRepository(h, tables, "NWLEGDTA")
	svc := application.NewService(repo, repo, repo, repo, output.FilePrinter{Dir: dir})
	counter := prometheus.NewCounterVec(prometheus.CounterOpts{Name: "test_invoices_total", Help: "test"}, []string{"status"})

	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	nw620rv1.RegisterNw620RServiceServer(srv, grpchandlers.NewHandler(svc, counter))
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &rig{client: nw620rv1.NewNw620RServiceClient(conn), fake: fake, tables: tables, dir: dir}
}

func (r *rig) seed(t *testing.T, tbl db2access.Table, kv ...string) {
	t.Helper()
	var as []db2access.Assign
	for i := 0; i < len(kv); i += 2 {
		as = append(as, db2access.Assign{Column: kv[i], Value: kv[i+1]})
	}
	st, err := tbl.Insert(as)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.fake.Seed(st); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) seedOrder(t *testing.T) {
	r.seed(t, r.tables.ORDHDR, "OHORD#", "2002", "OHCUST", "C0002", "OHODAT", "1000102", "OHFRT", "5.00", "OHSNAM", "Other")
	r.seed(t, r.tables.ORDHDR, "OHORD#", "1001", "OHCUST", "C0001", "OHODAT", "1000102", "OHFRT", "12.50",
		"OHSNAM", "Ship Name Inc", "OHSADR", "12 Dock Road", "OHSCTY", "Portsmouth", "OHSPST", "PO1 2AB", "OHSCNT", "UK")
	r.seed(t, r.tables.CUSMST, "CMCUST", "C0001", "CMNAME", "Customer One Ltd")
	r.seed(t, r.tables.PRDMST, "PMPRD#", "10", "PMNAME", "Widget")
	r.seed(t, r.tables.ORDDTL, "ODORD#", "1001", "ODLIN#", "2", "ODPRD#", "10", "ODQTY", "7", "ODPRIC", "19.99", "ODDISC", "0.05")
	r.seed(t, r.tables.ORDDTL, "ODORD#", "2002", "ODLIN#", "1", "ODPRD#", "10", "ODQTY", "1", "ODPRIC", "1.00", "ODDISC", "0.00")
	r.seed(t, r.tables.ORDDTL, "ODORD#", "1001", "ODLIN#", "1", "ODPRD#", "10", "ODQTY", "3", "ODPRIC", "10.00", "ODDISC", "0.15")
}

func code(err error) codes.Code { return status.Code(err) }

func TestNw620R_PrintsTheInvoice(t *testing.T) {
	r := newRig(t, "")
	r.seedOrder(t)
	resp, err := r.client.Nw620R(context.Background(), &nw620rv1.Nw620RRequest{Pord: 1001})
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetStatus() != "PRINTED" || resp.GetPord() != 1001 {
		t.Fatalf("response %v", resp)
	}
	raw, err := os.ReadFile(filepath.Join(r.dir, "NWINVOICE_1001.txt"))
	if err != nil {
		t.Fatal(err)
	}
	recs := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(recs) != 16 {
		t.Fatalf("records %d", len(recs))
	}
	if !strings.HasPrefix(recs[0], "ACME TRADING") || recs[2][32:40] != " 1/02/00" {
		t.Fatalf("heading %q / %q", recs[0], recs[2])
	}
	if strings.TrimSpace(recs[10][1:4]) != "1" || strings.TrimSpace(recs[11][1:4]) != "2" {
		t.Fatalf("lines must print in line-number order: %q %q", recs[10], recs[11])
	}
	if strings.TrimSpace(recs[15][81:96]) != "170.93" {
		t.Fatalf("total %q", recs[15])
	}
	for _, rec := range recs {
		if len(rec) != 132 {
			t.Fatalf("record length %d", len(rec))
		}
	}
}

func TestNw620R_OrderNotFoundPrintsNothing(t *testing.T) {
	r := newRig(t, "")
	r.seedOrder(t)
	resp, err := r.client.Nw620R(context.Background(), &nw620rv1.Nw620RRequest{Pord: 777})
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetStatus() != "ORDER_NOT_FOUND" || resp.GetPord() != 777 {
		t.Fatalf("response %v", resp)
	}
	if entries, _ := os.ReadDir(r.dir); len(entries) != 0 {
		t.Fatalf("no spooled file expected, found %d", len(entries))
	}
}

func TestNw620R_InvalidArgument(t *testing.T) {
	r := newRig(t, "")
	for _, pord := range []int32{0, -1, 10000000} {
		_, err := r.client.Nw620R(context.Background(), &nw620rv1.Nw620RRequest{Pord: pord})
		if code(err) != codes.InvalidArgument || !strings.Contains(status.Convert(err).Message(), "1 to 9999999") {
			t.Fatalf("pord %d: %v", pord, err)
		}
	}
}

func TestNw620R_StoreFailureIsUnavailableWithConstantMessage(t *testing.T) {
	r := newRig(t, "")
	r.seedOrder(t)
	r.fake.FailQuery("NWLIB.ORDHDR", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err := r.client.Nw620R(context.Background(), &nw620rv1.Nw620RRequest{Pord: 1001})
	if code(err) != codes.Unavailable {
		t.Fatalf("got %v", err)
	}
	if m := status.Convert(err).Message(); strings.Contains(m, "SQLSTATE") || strings.Contains(m, "NW16") {
		t.Fatalf("the cause leaked: %q", m)
	}
}

func TestNw620R_DataAreaOfAnotherLengthIsUnavailable(t *testing.T) {
	r := newRig(t, "")
	r.seedOrder(t)
	if err := r.fake.DeclareCharDataArea("NWLEGDTA", "NWCOMP", 30, false, "X"); err != nil {
		t.Fatal(err)
	}
	_, err := r.client.Nw620R(context.Background(), &nw620rv1.Nw620RRequest{Pord: 1001})
	if code(err) != codes.Unavailable {
		t.Fatalf("got %v", err)
	}
}

func TestNw620R_OutputFailureIsUnavailable(t *testing.T) {
	file := filepath.Join(t.TempDir(), "notadir")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, file)
	r.seedOrder(t)
	_, err := r.client.Nw620R(context.Background(), &nw620rv1.Nw620RRequest{Pord: 1001})
	if code(err) != codes.Unavailable {
		t.Fatalf("got %v", err)
	}
}

func TestNw620R_DeadlineExceeded(t *testing.T) {
	r := newRig(t, "")
	r.seedOrder(t)
	r.fake.SetLatency(500 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := r.client.Nw620R(ctx, &nw620rv1.Nw620RRequest{Pord: 1001})
	if c := code(err); c != codes.DeadlineExceeded {
		t.Fatalf("got %v", err)
	}
}
