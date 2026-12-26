// Command nw490r-services serves the NW490R product selection window.
package main

import (
	"context"
	"errors"
	"os"
	"time"

	"milton_prism/core/services/nw490r"
	"milton_prism/core/services/nw490r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw490r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn"
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

func main() {
	applog.InitLogger("nw490r")
	applog.ConfigureFromEnv()
	if err := run(); err != nil {
		applog.Fatalf("nw490r: %v", err)
	}
}

func run() error {
	cfg, err := svcruntime.ConfigFromEnv("nw490r", os.Getenv)
	if err != nil {
		return err
	}
	srv, err := svcruntime.NewServer(cfg, svcruntime.WithUnaryInterceptors(grpc_handlers.RequestContextInterceptor()))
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
	table, err := repositories.ProductTable(dbCfg.Library)
	if err != nil {
		return err
	}

	// The service only reads PRDMST: no written tables, so no journaling check.
	var holder svcruntime.Holder[*db2access.Store]
	repo := repositories.NewDb2ProductRepository(&holder, table)
	ctx := context.Background()
	holder.Start(ctx, func(c context.Context) (*db2access.Store, error) {
		return db2access.Open(c, ibmi.Driver{}, dbCfg)
	}, 5*time.Second,
		svcruntime.WithPermanentErrors(isPermanent),
		svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", holder.Close)
	srv.SetReadiness(func(c context.Context) error {
		if err := holder.Ready(c); err != nil {
			return err
		}
		return repo.Ping(c)
	})

	if err := nw490r.Register(srv.GRPC(), repo, stateCfg); err != nil {
		return err
	}

	return srv.Run(ctx)
}

// isPermanent: a rejected password or a bad configuration will not fix itself.
func isPermanent(err error) bool {
	var dbErr *db2access.Error
	if errors.As(err, &dbErr) {
		return dbErr.SQLState == "28000" || dbErr.SQLState == db2access.SQLStateCCSIDMismatch
	}
	return false
}
