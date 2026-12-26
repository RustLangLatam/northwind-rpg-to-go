package grpc_handlers_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"milton_prism/core/services/nw400r"
	"milton_prism/core/services/nw400r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw400r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

type staticStore struct{ s *db2access.Store }

func (x staticStore) Do(fn func(*db2access.Store) error) error { return fn(x.s) }

type fixture struct {
	t      *testing.T
	fake   *db2fake.Fake
	tables repositories.Tables
	screen pb.Nw400RScreenClient
	prog   pb.Nw400RServiceClient
}

func cert(t *testing.T, cn string, parent *x509.Certificate, parentKey *ecdsa.PrivateKey, isCA bool) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	clock, err := svcruntime.ClockFromEnv(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	now := clock.Now()
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: cn}, DNSNames: []string{cn},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		IsCA:        isCA, BasicConstraintsValid: true}
	if isCA {
		tpl.DNSNames = nil
	}
	if parent == nil {
		parent, parentKey = tpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return c, key
}

func writePEM(t *testing.T, path, typ string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
}

// start runs the real runtime (mTLS, status mapping, deadlines) around the service.
func start(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	t.Setenv("SERVICE_TIME_ZONE", "UTC")
	dir := t.TempDir()
	ca, caKey := cert(t, "test-ca", nil, nil, true)
	srvCert, srvKey := cert(t, "localhost", ca, caKey, false)
	cli, cliKey := cert(t, "nw400r-caller", ca, caKey, false)
	writePEM(t, filepath.Join(dir, "ca.pem"), "CERTIFICATE", ca.Raw)
	writePEM(t, filepath.Join(dir, "server.pem"), "CERTIFICATE", srvCert.Raw)
	kb, _ := x509.MarshalECPrivateKey(srvKey)
	writePEM(t, filepath.Join(dir, "server.key"), "EC PRIVATE KEY", kb)
	pool := x509.NewCertPool()
	pool.AddCert(ca)

	base := 30000 + os.Getpid()%20000
	t.Setenv(svcruntime.EnvGRPCHost, "127.0.0.1")
	t.Setenv(svcruntime.EnvGRPCPort, strconv.Itoa(base))
	t.Setenv(svcruntime.EnvMetricsHost, "127.0.0.1")
	t.Setenv(svcruntime.EnvMetricsPort, strconv.Itoa(base+20000))
	t.Setenv(svcruntime.EnvTLSCertFile, filepath.Join(dir, "server.pem"))
	t.Setenv(svcruntime.EnvTLSKeyFile, filepath.Join(dir, "server.key"))
	t.Setenv(svcruntime.EnvTLSClientCAFile, filepath.Join(dir, "ca.pem"))
	t.Setenv(svcruntime.EnvAuthMode, "mtls")
	t.Setenv(svcruntime.EnvMTLSAllowedClients, "dns:nw400r-caller")
	t.Setenv(svcruntime.EnvDefaultTimeout, "5s")
	cfg, err := svcruntime.ConfigFromEnv("nw400r", os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}

	tables, err := repositories.NewTables("NWLIB")
	if err != nil {
		t.Fatal(err)
	}
	fake := db2fake.New()
	fake.Declare(tables.Prdmst, tables.Supmst, tables.Codtbl)
	fake.Journal(tables.Prdmst.Qualified(), true)
	fake.ShuffleUnordered(5)
	if err := fake.DeclareDataArea("NWLEGDTA", "NWNXTPRD", 5, 0, "100"); err != nil {
		t.Fatal(err)
	}
	dbCfg := db2access.Config{Host: "ibmi.example", Library: "NWLIB", User: "NWUSER", Password: "pw-for-tests", CommitMode: db2access.CommitCS, CCSID: 37}
	store, err := db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, dbCfg, tables.Prdmst)
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 9)
	}
	ss, err := screenstate.New(key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nw400r.Build(srv.GRPC(), nw400r.Deps{Store: staticStore{store}, Tables: tables, DB2: dbCfg,
		DataAreaLibrary: "NWLEGDTA", ScreenState: ss, Registry: srv.Registry()}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- srv.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("Run did not return")
		}
		_ = store.Close()
	})

	tc := &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{cli.Raw}, PrivateKey: cliKey}}}
	conn, err := grpc.NewClient(cfg.GRPCAddr, grpc.WithTransportCredentials(credentials.NewTLS(tc)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return &fixture{t: t, fake: fake, tables: tables, screen: pb.NewNw400RScreenClient(conn), prog: pb.NewNw400RServiceClient(conn)}
}

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func (f *fixture) seedProduct(prd int64, name string) {
	f.t.Helper()
	i := strconv.FormatInt
	st, err := f.tables.Prdmst.Insert([]db2access.Assign{{Column: "PMPRD#", Value: i(prd, 10)}, {Column: "PMNAME", Value: name},
		{Column: "PMSUP#", Value: "7"}, {Column: "PMCATG", Value: "7"}, {Column: "PMPRIC", Value: "3.25"}, {Column: "PMSTCK", Value: "4"}, {Column: "PMDISC", Value: "N"}})
	if err == nil {
		err = f.fake.Seed(st)
	}
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) seedLookups() {
	f.t.Helper()
	sup, err := f.tables.Supmst.Insert([]db2access.Assign{{Column: "SMSUP#", Value: "7"}, {Column: "SMNAME", Value: "Acme"}})
	if err == nil {
		err = f.fake.Seed(sup)
	}
	cat, err2 := f.tables.Codtbl.Insert([]db2access.Assign{{Column: "CTTYPE", Value: "CAT"}, {Column: "CTCODE", Value: "007"}, {Column: "CTDESC", Value: "Beverages"}})
	if err2 == nil {
		err2 = f.fake.Seed(cat)
	}
	if err != nil || err2 != nil {
		f.t.Fatal(err, err2)
	}
}

func code(t *testing.T, err error) codes.Code {
	t.Helper()
	if err == nil {
		return codes.OK
	}
	return status.Code(err)
}

func TestDescribeScreenServesTheDescriptor(t *testing.T) {
	f := start(t)
	d, err := f.screen.DescribeScreen(ctxT(t), &pb.Nw400RDescribeScreenRequest{}, grpc.WaitForReady(true))
	if err != nil {
		t.Fatal(err)
	}
	if d.GetProgram() != "NW400R" || d.GetDisplayFile() != "NW400D" || len(d.GetFormats()) != 5 {
		t.Fatalf("%v", d)
	}
}

func TestListAddAndStatusCodesOnTheWire(t *testing.T) {
	f := start(t)
	f.seedLookups()
	f.seedProduct(1, "Chai")
	ctx := ctxT(t)

	first, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{}, grpc.WaitForReady(true))
	if err != nil || first.GetNext() != "SFLCTL" || !first.GetInd_31() || !first.GetInd_32() || !first.GetInd_34() || first.GetScreenState() == "" {
		t.Fatalf("%v %v", first, err)
	}
	page, err := f.screen.Sflrec(ctx, &pb.Nw400RSflrecRequest{PageToken: first.GetPageToken(), ScreenState: first.GetScreenState()})
	if err != nil || len(page.GetRows()) != 1 || page.GetRows()[0].GetS1Name() != "Chai" || page.GetRows()[0].GetS1Pric() != "3.25" ||
		!page.GetEndOfList() || page.GetPageSize() != 12 || page.GetNext() != "SFLCTL" {
		t.Fatalf("%v %v", page, err)
	}

	// F6: the add screen is shown inside the response
	add, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{Key: pb.Nw400RKey_NW400R_KEY_CF06, ScreenState: first.GetScreenState()})
	if err != nil || add.GetNext() != "DTLREC" || add.GetShown().GetDtlrec().GetD1Mode() != "ADD" || add.GetShown().GetDtlrec().GetD1Prd() != 100 {
		t.Fatalf("%v %v", add, err)
	}
	st := add.GetShown().GetDtlrec().GetScreenState()

	// an edit error keeps the format and sets the indicator and message
	bad, err := f.screen.Dtlrec(ctx, &pb.Nw400RDtlrecRequest{ScreenState: st, D1Sup: 7, D1Catg: 7, D1Disc: "N"})
	if err != nil || bad.GetNext() != "DTLREC" || !bad.GetInd_51() || bad.GetD1Msg() != "Product name is required" || bad.GetD1Supn() != "Acme" || bad.GetD1Catn() != "Beverages" {
		t.Fatalf("%v %v", bad, err)
	}
	ok, err := f.screen.Dtlrec(ctx, &pb.Nw400RDtlrecRequest{ScreenState: bad.GetScreenState(), D1Name: "Tofu", D1Sup: 7, D1Catg: 7,
		D1Pric: "10.10", D1Stck: 2, D1Disc: "N"})
	if err != nil || ok.GetNext() != "SFLCTL" || ok.GetShown().GetSflctl().GetMessage() != "Product added" {
		t.Fatalf("%v %v", ok, err)
	}
	if v, _ := f.fake.DataAreaValue("NWLEGDTA", "NWNXTPRD"); v != "101" {
		t.Fatalf("data area %s", v)
	}

	// status codes
	if _, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{ScreenState: "tampered"}); code(t, err) != codes.InvalidArgument {
		t.Fatalf("tampered: %v", err)
	}
	if _, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{Key: pb.Nw400RKey(99)}); code(t, err) != codes.InvalidArgument {
		t.Fatalf("key: %v", err)
	}
	if _, err := f.screen.Dltrec(ctx, &pb.Nw400RDltrecRequest{ScreenState: ok.GetShown().GetSflctl().GetScreenState(), D2Conf: "Y"}); code(t, err) != codes.FailedPrecondition {
		t.Fatalf("wrong screen: %v", err)
	}
	if _, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{C1Pos: "123456789012345678901", ScreenState: first.GetScreenState()}); code(t, err) != codes.InvalidArgument {
		t.Fatalf("long position: %v", err)
	}
	if _, err := f.screen.Fmt01(ctx, &pb.Nw400RFmt01Request{Key: pb.Nw400RKey_NW400R_KEY_CF12, ScreenState: first.GetScreenState()}); err != nil {
		t.Fatal(err)
	}
}

func TestValuesRefusalCarriesTheNewStateOnTheWire(t *testing.T) {
	f := start(t)
	f.seedProduct(1, "Chai")
	ctx := ctxT(t)
	first, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{}, grpc.WaitForReady(true))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.screen.Sflrec(ctx, &pb.Nw400RSflrecRequest{PageToken: first.GetPageToken(), ScreenState: first.GetScreenState(),
		Rows: []*pb.Nw400RSflrecRow{{S1Prd: 1, S1Opt: "9"}}})
	field, state, isRefusal := screengrpc.StateOf(err)
	if code(t, err) != codes.InvalidArgument || !isRefusal || field != "s1opt" || state == "" {
		t.Fatalf("%v", err)
	}
}

func TestOptionsOnTheWire(t *testing.T) {
	f := start(t)
	f.seedLookups()
	f.seedProduct(1, "Chai")
	ctx := ctxT(t)
	first, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{}, grpc.WaitForReady(true))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.screen.Sflrec(ctx, &pb.Nw400RSflrecRequest{PageToken: first.GetPageToken(), ScreenState: first.GetScreenState(),
		Rows: []*pb.Nw400RSflrecRow{{S1Prd: 1, S1Opt: "5"}}})
	if err != nil || r.GetNext() != "DTLREC" || r.GetShown().GetDtlrec().GetD1Mode() != "DISPLAY" || !r.GetShown().GetDtlrec().GetInd_41() ||
		r.GetShown().GetDtlrec().GetD1Name() != "Chai" {
		t.Fatalf("%v %v", r, err)
	}
	back, err := f.screen.Dtlrec(ctx, &pb.Nw400RDtlrecRequest{ScreenState: r.GetShown().GetDtlrec().GetScreenState()})
	if err != nil || back.GetNext() != "SFLCTL" {
		t.Fatalf("%v %v", back, err)
	}
	del, err := f.screen.Sflrec(ctx, &pb.Nw400RSflrecRequest{PageToken: back.GetShown().GetSflctl().GetPageToken(), ScreenState: back.GetShown().GetSflctl().GetScreenState(),
		Rows: []*pb.Nw400RSflrecRow{{S1Prd: 1, S1Opt: "4"}}})
	if err != nil || del.GetNext() != "DLTREC" || del.GetShown().GetDltrec().GetD2Name() != "Chai" || del.GetShown().GetDltrec().GetD2Conf() != "N" {
		t.Fatalf("%v %v", del, err)
	}
	gone, err := f.screen.Dltrec(ctx, &pb.Nw400RDltrecRequest{Key: pb.Nw400RKey_NW400R_KEY_ENTER, D2Conf: "Y", ScreenState: del.GetShown().GetDltrec().GetScreenState()})
	if err != nil || gone.GetNext() != "SFLCTL" || gone.GetShown().GetSflctl().GetMessage() != "No products found" { // MSG(6) replaces MSG(4): the list is empty
		t.Fatalf("%v %v", gone, err)
	}
	if _, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{Key: pb.Nw400RKey_NW400R_KEY_CF03, ScreenState: gone.GetShown().GetSflctl().GetScreenState()}); err != nil {
		t.Fatal(err)
	}
}

func TestDatastoreFailureAndDeadlineOnTheWire(t *testing.T) {
	f := start(t)
	ctx := ctxT(t)
	if r, err := f.prog.Nw400R(ctx, &pb.Nw400RRequest{}, grpc.WaitForReady(true)); err != nil || r.GetStatus() != "OK" {
		t.Fatalf("%v %v", r, err)
	}
	f.fake.FailQuery("NWLIB.PRDMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{}); code(t, err) != codes.Unavailable {
		t.Fatalf("lock timeout: %v", err)
	}
	f.fake.FailQuery("NWLIB.PRDMST", db2fake.DBError{SQLSTATE: "58004", SQLCODE: -901})
	if _, err := f.screen.Sflctl(ctx, &pb.Nw400RSflctlRequest{}); code(t, err) != codes.Internal {
		t.Fatalf("system error: %v", err)
	}
	f.fake.FailQuery("NWLIB.PRDMST", nil)
	f.fake.FailQuery("NWLIB.CODTBL", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	if _, err := f.prog.Nw400R(ctx, &pb.Nw400RRequest{}); code(t, err) != codes.Unavailable {
		t.Fatalf("program rpc: %v", err)
	}
	f.fake.FailQuery("NWLIB.CODTBL", nil)

	f.fake.SetLatency(2 * time.Second)
	short, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := f.screen.Sflctl(short, &pb.Nw400RSflctlRequest{}); code(t, err) != codes.DeadlineExceeded {
		t.Fatalf("deadline: %v", err)
	}
}
