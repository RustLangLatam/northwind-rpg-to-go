// Command nw700r-services serves the NW700R customer list by country.
package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	nw700r "milton_prism/core/services/nw700r"
	"milton_prism/core/services/nw700r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn"
	applog "milton_prism/pkg/log"
)

func main() {
	if err := run(); err != nil {
		applog.Fatalf("nw700r-services: %v", err)
	}
}

func run() error {
	applog.InitLogger("nw700r")
	applog.ConfigureFromEnv()

	cfg, err := svcruntime.ConfigFromEnv("nw700r", os.Getenv)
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
	table, err := repositories.CusmstTable(dbCfg.Library)
	if err != nil {
		return err
	}
	outDir := strings.TrimSpace(os.Getenv("NW700R_REPORT_DIR"))
	if outDir == "" {
		return errors.New("NW700R_REPORT_DIR must name the directory the report is written to")
	}

	ctx := context.Background()
	var holder svcruntime.Holder[*db2access.Store]
	// The service only reads CUSMST: no written table, so no journaling check.
	holder.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg)
	}, 5*time.Second,
		svcruntime.WithPermanentErrors(isPermanentOpenError),
		svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", holder.Close)

	ready, err := nw700r.BuildNw700rServer(nw700r.Deps{
		Store: &holder, Table: table, JobCCSID: dbCfg.CCSID, OutputDir: outDir,
		LogLines: strings.EqualFold(strings.TrimSpace(os.Getenv("NW700R_REPORT_LOG")), "true"),
		Clock:    clock,
	}, srv.GRPC(), srv.Registry())
	if err != nil {
		return err
	}
	srv.SetReadiness(ready)

	return srv.Run(ctx)
}

// isPermanentOpenError: retrying cannot fix a rejected sign-on (SQLSTATE class 28) or a
// configuration the store refuses before any connect (an error that is not a Db2 error).
func isPermanentOpenError(err error) bool {
	var dbErr *db2access.Error
	if errors.As(err, &dbErr) {
		return strings.HasPrefix(dbErr.SQLState, "28")
	}
	return true
}
