// Command nw200r-services runs the NW200R Employee Master Maintenance service.
package main

import (
	"context"
	"errors"
	"os"
	"time"

	"milton_prism/core/services/nw200r"
	"milton_prism/core/services/nw200r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn" // links the IBM i driver
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

const storeRetry = 5 * time.Second

func main() {
	applog.InitLogger("nw200r")
	applog.ConfigureFromEnv()
	if err := run(); err != nil {
		applog.Errorf("nw200r: %v", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := svcruntime.ConfigFromEnv("nw200r", os.Getenv)
	if err != nil {
		return err
	}
	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	if dbCfg.CommitMode, err = db2access.ParseCommitMode(os.Getenv(db2access.EnvCommitMode)); err != nil {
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
	var store svcruntime.Holder[*db2access.Store]
	store.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg, tables.All()...)
	}, storeRetry, svcruntime.WithPermanentErrors(isPermanent), svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", store.Close)
	if err := nw200r.Build(srv, nw200r.Deps{Store: &store, Tables: tables, Mode: dbCfg.CommitMode, State: stateCfg}); err != nil {
		return err
	}
	return srv.Run(context.Background())
}

// isPermanent: a rejected sign-on or an unjournaled table is not fixed by retrying.
func isPermanent(err error) bool {
	var dbErr *db2access.Error
	if errors.As(err, &dbErr) {
		return dbErr.Journal() || len(dbErr.SQLState) >= 2 && dbErr.SQLState[:2] == "28"
	}
	return false
}
