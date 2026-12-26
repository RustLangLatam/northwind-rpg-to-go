// Command nw510r-services serves the NW510R port (employee territories).
package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	nw510r "milton_prism/core/services/nw510r"
	grpchandlers "milton_prism/core/services/nw510r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw510r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn" // links the IBM i driver
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

func main() {
	if err := run(); err != nil {
		applog.Errorf("nw510r: %v", err)
		os.Exit(1)
	}
}

// isPermanent: a rejected sign-on or a table that is not journaled is not fixed by retrying.
func isPermanent(err error) bool {
	var dbErr *db2access.Error
	return errors.As(err, &dbErr) && (dbErr.Journal() || strings.HasPrefix(dbErr.SQLState, "28"))
}

func run() error {
	applog.InitLogger("nw510r")
	applog.ConfigureFromEnv()

	cfg, err := svcruntime.ConfigFromEnv("nw510r", os.Getenv)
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
	srv, err := svcruntime.NewServer(cfg, svcruntime.WithUnaryInterceptors(grpchandlers.RequestContext))
	if err != nil {
		return err
	}

	ctx := context.Background()
	var store svcruntime.Holder[*db2access.Store]
	store.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		// EMPTER is the only table this service writes.
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg, tables.Empter)
	}, 5*time.Second, svcruntime.WithPermanentErrors(isPermanent), svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", store.Close)

	repo, err := nw510r.Build(srv, &store, tables, stateCfg)
	if err != nil {
		return err
	}
	srv.SetReadiness(func(ctx context.Context) error {
		if err := store.Ready(ctx); err != nil {
			return err
		}
		return repo.Ping(ctx)
	})
	return srv.Run(ctx)
}
