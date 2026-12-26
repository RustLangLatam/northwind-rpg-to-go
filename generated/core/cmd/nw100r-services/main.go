// Command nw100r-services runs the NW100R customer master maintenance service.
package main

import (
	"context"
	"errors"
	"os"
	"time"

	"milton_prism/core/services/nw100r"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn"
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

// storeRetry is the pause between connection attempts to Db2.
const storeRetry = 5 * time.Second

func main() {
	if err := run(); err != nil {
		applog.Errorf("nw100r: %v", err)
		os.Exit(1)
	}
}

// isPermanent is an open error that retrying cannot fix: a rejected sign-on, a table the
// commit mode cannot write, a CCSID the host does not have.
func isPermanent(err error) bool {
	var de *db2access.Error
	if !errors.As(err, &de) {
		return false
	}
	return de.SQLState == "28000" || de.SQLCode == -30082 || de.Journal() || de.SQLState == db2access.SQLStateCCSIDMismatch
}

func run() error {
	applog.InitLogger("nw100r")
	applog.ConfigureFromEnv()
	cfg, err := svcruntime.ConfigFromEnv("nw100r", os.Getenv)
	if err != nil {
		return err
	}
	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	ss, err := screenstate.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	clock, err := svcruntime.ClockFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	tables, err := nw100r.WrittenTables(dbCfg.Library)
	if err != nil {
		return err
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		return err
	}
	holder := &svcruntime.Holder[*db2access.Store]{}
	ready, err := nw100r.Build(srv.GRPC(), nw100r.Deps{Store: holder, DB2: dbCfg, Screen: ss, Clock: clock, Registry: srv.Registry()})
	if err != nil {
		return err
	}
	srv.SetReadiness(ready)
	srv.OnShutdownNamed("db2", holder.Close)
	ctx := context.Background()
	holder.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg, tables...)
	}, storeRetry, svcruntime.WithPermanentErrors(isPermanent), svcruntime.WithOnPermanent(srv.Fail))
	return srv.Run(ctx)
}
