// Command nw400r-services serves program NW400R (product master maintenance).
package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"milton_prism/core/services/nw400r"
	"milton_prism/core/services/nw400r/infrastructure/peers"
	"milton_prism/core/services/nw400r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn" // links the IBM i driver
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

const (
	serviceName     = "nw400r"
	defaultDataLib  = "NWLEGDTA"
	storeRetryEvery = 5 * time.Second
)

func main() {
	if err := run(); err != nil {
		applog.Errorf("%s stopped: %v", serviceName, err)
		os.Exit(1)
	}
}

// isAuthError: a rejected sign-on (SQLSTATE class 28) is permanent, retrying risks locking the profile.
func isAuthError(err error) bool {
	var dbe *db2access.Error
	return errors.As(err, &dbe) && strings.HasPrefix(dbe.SQLState, "28")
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
	ss, err := screenstate.ConfigFromEnv(os.Getenv)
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
		// PRDMST is the only table this service writes: Open checks that it is journaled.
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg, tables.Prdmst)
	}, storeRetryEvery, svcruntime.WithPermanentErrors(isAuthError), svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", holder.Close)

	lib := strings.TrimSpace(os.Getenv("DATA_AREA_LIBRARY_NWNXTPRD"))
	if lib == "" {
		lib = defaultDataLib
	}
	built, err := nw400r.Build(srv.GRPC(), nw400r.Deps{Store: &holder, Tables: tables, DB2: dbCfg,
		DataAreaLibrary: lib, ScreenState: ss, Registry: srv.Registry()})
	if err != nil {
		return err
	}
	srv.SetReadiness(func(ctx context.Context) error {
		if err := holder.Ready(ctx); err != nil {
			return err
		}
		return built.Ready(ctx)
	})

	clients, err := peers.New(peers.Config{Nw300rAddr: os.Getenv("NW300R_GRPC_ADDR"), Nw500rAddr: os.Getenv("NW500R_GRPC_ADDR")})
	if err != nil {
		return err
	}
	srv.OnShutdownNamed("peers", clients.Close)

	return srv.Run(ctx)
}
