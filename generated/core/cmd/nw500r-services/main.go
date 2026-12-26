// Command nw500r-services runs the NW500R code table maintenance service.
package main

import (
	"context"
	"errors"
	"os"
	"time"

	nw500r "milton_prism/core/services/nw500r"
	"milton_prism/core/services/nw500r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn" // links the IBM i driver
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

const storeRetry = 5 * time.Second

func main() {
	if err := run(); err != nil {
		applog.Errorf("nw500r: stopped: %v", err)
		os.Exit(1)
	}
}

// isPermanent: a rejected password, an authorization failure or an unjournaled table will not
// heal by retrying.
func isPermanent(err error) bool {
	var e *db2access.Error
	if !errors.As(err, &e) {
		return false
	}
	return e.Journal() || e.SQLState == "28000" || e.SQLState == "42501" || e.SQLCode == -30082 || e.SQLCode == -551
}

func run() error {
	applog.InitLogger("nw500r")
	applog.ConfigureFromEnv()

	cfg, err := svcruntime.ConfigFromEnv("nw500r", os.Getenv)
	if err != nil {
		return err
	}
	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	scr, err := screenstate.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	table, err := repositories.NewTable(dbCfg.Library)
	if err != nil {
		return err
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		return err
	}
	ctx := context.Background()
	holder := &svcruntime.Holder[*db2access.Store]{}
	holder.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg, table)
	}, storeRetry, svcruntime.WithPermanentErrors(isPermanent), svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", holder.Close)

	if err := nw500r.Build(srv, nw500r.Deps{Store: holder, Table: table, Mode: dbCfg.CommitMode, Screen: scr}); err != nil {
		return err
	}
	return srv.Run(ctx)
}
