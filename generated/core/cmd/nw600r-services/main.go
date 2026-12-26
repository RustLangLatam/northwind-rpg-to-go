// Command nw600r-services serves the NW600R order entry program.
package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"milton_prism/core/services/nw600r"
	"milton_prism/core/services/nw600r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn"
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

func main() {
	if err := run(); err != nil {
		applog.Errorf("nw600r: stopped: %v", err)
		os.Exit(1)
	}
}

// libraryOf is DATA_AREA_LIBRARY_<NAME>, defaulting to the library of the contract.
func libraryOf(name string) string {
	if v := strings.TrimSpace(os.Getenv("DATA_AREA_LIBRARY_" + name)); v != "" {
		return v
	}
	return "NWLEGDTA"
}

// permanent tells the open errors retrying cannot fix: a configuration the store refuses,
// an unjournaled table or a rejected sign-on.
func permanent(err error) bool {
	var e *db2access.Error
	if !errors.As(err, &e) {
		return true
	}
	return e.Journal() || strings.HasPrefix(e.SQLState, "28")
}

func run() error {
	applog.InitLogger("nw600r")
	applog.ConfigureFromEnv()
	cfg, err := svcruntime.ConfigFromEnv("nw600r", os.Getenv)
	if err != nil {
		return err
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		return err
	}
	clock, err := svcruntime.ClockFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	tables, err := repositories.NewTables(dbCfg.Library)
	if err != nil {
		return err
	}
	ss, err := screenstate.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}

	ctx := context.Background()
	holder := &svcruntime.Holder[*db2access.Store]{}
	holder.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg, tables.Written()...)
	}, 5*time.Second, svcruntime.WithPermanentErrors(permanent), svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", holder.Close)
	srv.SetReadiness(nw600r.ReadyCheck(holder, tables))

	err = nw600r.Register(srv.GRPC(), nw600r.Deps{
		Store:      holder,
		Tables:     tables,
		CommitMode: dbCfg.CommitMode,
		Libraries: repositories.Libraries{
			OrderNumber: libraryOf("NWNXTORD"),
			Company:     libraryOf("NWCOMP"),
		},
		PrintDir:    os.Getenv("PRINT_OUTPUT_DIR"),
		Clock:       clock,
		ScreenState: ss,
	})
	if err != nil {
		return err
	}
	return srv.Run(ctx)
}
