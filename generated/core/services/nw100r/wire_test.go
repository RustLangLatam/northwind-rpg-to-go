package nw100r_test

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"

	"milton_prism/core/services/nw100r"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/screenstate"
)

func TestBuild_RegistersTheServicesAndReadinessPingsTheStore(t *testing.T) {
	e := newEnv(t, "*CS")
	key := make([]byte, screenstate.MinKeyLen)
	for i := range key {
		key[i] = 3
	}
	ss, err := screenstate.New(key)
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	deps := nw100r.Deps{Store: e.hold, DB2: e.cfg, Screen: ss, Registry: reg,
		Clock: svcruntime.NewClock(time.FixedZone("test", 0), func() time.Time { return e.now })}
	srv := grpc.NewServer()
	ready, err := nw100r.Build(srv, deps)
	if err != nil {
		t.Fatal(err)
	}
	info := srv.GetServiceInfo()
	if len(info["milton_prism.services.nw100r.v1.Nw100rScreen"].Methods) != 7 || len(info["milton_prism.services.nw100r.v1.Nw100rService"].Methods) != 1 {
		t.Fatalf("%v", info)
	}
	if err := ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.fake.FailQuery(e.table.Qualified(), dbError("08001"))
	if err := ready(context.Background()); err == nil {
		t.Fatal("readiness pings the store")
	}
	if _, err := nw100r.Build(grpc.NewServer(), deps); err == nil {
		t.Fatal("the call counter is registered once")
	}
	if err := e.hold.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := ready(context.Background()); err == nil {
		t.Fatal("not ready once the store is closed")
	}
}

func TestWrittenTables_AreCusmstOnly(t *testing.T) {
	tables, err := nw100r.WrittenTables("NWLIB")
	if err != nil || len(tables) != 1 || tables[0].Qualified() != "NWLIB.CUSMST" {
		t.Fatalf("%v %v", tables, err)
	}
}
