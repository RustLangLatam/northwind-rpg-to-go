// Command nw300r-services runs the supplier master maintenance service (RPG NW300R).
package main

import (
	"context"
	"errors"
	"os"
	"time"

	nw300r "milton_prism/core/services/nw300r"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn"
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/screenstate"
)

const storeRetry = 5 * time.Second

func main() {
	applog.InitLogger("nw300r")
	applog.ConfigureFromEnv()
	if err := run(); err != nil {
		applog.Errorf("nw300r: stopped: %v", err)
		os.Exit(1)
	}
}

// isPermanent is a sign-on or authority failure: retrying cannot fix it.
func isPermanent(err error) bool {
	var dbe *db2access.Error
	if !errors.As(err, &dbe) {
		return false
	}
	return dbe.SQLState == "28000" || dbe.SQLState == "42501" || dbe.SQLCode == -30082 || dbe.Journal()
}

func run() error {
	ctx := context.Background()
	cfg, err := svcruntime.ConfigFromEnv("nw300r", os.Getenv)
	if err != nil {
		return err
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		return err
	}
	db2cfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	ss, err := screenstate.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	tables, err := nw300r.Tables(db2cfg.Library)
	if err != nil {
		return err
	}
	var holder svcruntime.Holder[*db2access.Store]
	holder.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, db2cfg, tables...)
	}, storeRetry, svcruntime.WithPermanentErrors(isPermanent), svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", holder.Close)
	if err := nw300r.Build(srv, &holder, db2cfg, ss); err != nil {
		return err
	}
	return srv.Run(ctx)
}
