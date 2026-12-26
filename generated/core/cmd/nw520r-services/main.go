// Command nw520r-services serves the NW520R customer demographic types program.
package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	nw520r "milton_prism/core/services/nw520r"
	"milton_prism/core/services/nw520r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn"
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

func main() {
	applog.InitLogger("nw520r")
	applog.ConfigureFromEnv()
	if err := run(); err != nil {
		applog.Errorf("nw520r: stopped: %v", err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()
	cfg, err := svcruntime.ConfigFromEnv("nw520r", os.Getenv)
	if err != nil {
		return err
	}
	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	screenCfg, err := screenstate.ConfigFromEnv(os.Getenv)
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
	holder := &svcruntime.Holder[*db2access.Store]{}
	srv.OnShutdownNamed("db2", holder.Close)
	if err := nw520r.Build(srv, holder, tables, dbCfg.CommitMode, screenCfg); err != nil {
		return err
	}
	holder.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg, tables.Written()...)
	}, 5*time.Second, svcruntime.WithPermanentErrors(permanent), svcruntime.WithOnPermanent(srv.Fail))
	return srv.Run(ctx)
}

// permanent reports an open error that retrying cannot fix: a rejected sign-on, an
// unjournaled table, or a configuration the driver refuses before it connects.
func permanent(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var dbErr *db2access.Error
	if errors.As(err, &dbErr) {
		return dbErr.Journal() || strings.HasPrefix(dbErr.SQLState, "28")
	}
	return true
}
