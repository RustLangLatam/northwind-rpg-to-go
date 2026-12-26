// Command nw610r-services runs the NW610R order inquiry on the platform runtime.
package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	nw610r "milton_prism/core/services/nw610r"
	"milton_prism/core/services/nw610r/infrastructure/repositories"
	"milton_prism/core/services/nw610r/infrastructure/spool"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn" // links the IBM i driver
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

const serviceName = "nw610r"

// storeRetry is how long the holder waits between connection attempts.
const storeRetry = 5 * time.Second

func main() {
	if err := run(); err != nil {
		applog.Errorf("%s stopped: %v", serviceName, err)
		os.Exit(1)
	}
}

// permanent tells the holder which open errors retrying cannot fix: a rejected sign-on, a
// CCSID mismatch or a written table that is not journaled.
func permanent(err error) bool {
	var dbErr *db2access.Error
	if !errors.As(err, &dbErr) {
		return false
	}
	return strings.HasPrefix(dbErr.SQLState, "28") || dbErr.SQLState == db2access.SQLStateCCSIDMismatch || dbErr.Journal()
}

func run() error {
	applog.InitLogger(serviceName)
	applog.ConfigureFromEnv()

	cfg, err := svcruntime.ConfigFromEnv(serviceName, os.Getenv)
	if err != nil {
		return err
	}
	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	stateCfg, err := screenstate.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	tables, err := repositories.NewTables(dbCfg.Library)
	if err != nil {
		return err
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		return err
	}

	ctx := context.Background()
	var holder svcruntime.Holder[*db2access.Store]
	holder.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg, tables.Written()...)
	}, storeRetry, svcruntime.WithPermanentErrors(permanent), svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", holder.Close)

	repo := repositories.NewDB2(&holder, dbCfg, tables)
	svc, err := nw610r.Build(repo, spool.NewFileWriter(os.Getenv("PRINT_OUTPUT_DIR")), stateCfg)
	if err != nil {
		return err
	}
	srv.SetReadiness(svc.Ping)
	nw610r.Register(srv.GRPC(), svc)
	return srv.Run(ctx)
}
