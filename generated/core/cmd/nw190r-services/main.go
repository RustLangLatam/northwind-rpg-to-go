// Command nw190r-services runs the NW190R customer selection window.
package main

import (
	"context"
	"errors"
	"os"
	"time"

	"milton_prism/core/services/nw190r"
	"milton_prism/core/services/nw190r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn"
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

const storeRetry = 5 * time.Second

func main() {
	applog.InitLogger("nw190r")
	applog.ConfigureFromEnv()
	if err := run(); err != nil {
		applog.Errorf("nw190r: %v", err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()
	cfg, err := svcruntime.ConfigFromEnv("nw190r", os.Getenv)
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
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		return err
	}
	table, err := repositories.NewCustomerTable(dbCfg.Library)
	if err != nil {
		return err
	}
	store := &svcruntime.Holder[*db2access.Store]{}
	repo := repositories.NewDb2CustomerRepository(store, table)
	if err := nw190r.Build(srv.GRPC(), repo, stateCfg); err != nil {
		return err
	}
	// The service only reads: no table is declared as written, so no journal check.
	store.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg)
	}, storeRetry, svcruntime.WithPermanentErrors(permanentStoreError), svcruntime.WithOnPermanent(srv.Fail))
	srv.SetReadiness(func(ctx context.Context) error {
		if err := store.Ready(ctx); err != nil {
			return err
		}
		return repo.Ping(ctx)
	})
	srv.OnShutdownNamed("db2", store.Close)
	return srv.Run(ctx)
}

// permanentStoreError is a rejected sign-on or a startup check that retrying cannot fix.
func permanentStoreError(err error) bool {
	var dbErr *db2access.Error
	if !errors.As(err, &dbErr) {
		return false
	}
	return dbErr.SQLState == "28000" || dbErr.SQLCode == -30082 || dbErr.Op == "startup"
}
