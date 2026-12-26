// Command nw620r-services serves the NW620R invoice print service.
package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	nw620r "milton_prism/core/services/nw620r"
	"milton_prism/core/services/nw620r/infrastructure/db2"
	"milton_prism/core/services/nw620r/infrastructure/output"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/ibmi"
	_ "milton_prism/pkg/db2access/ibmi/i400conn" // links the IBM i driver
	applog "milton_prism/pkg/log"
)

const service = "nw620r"

func main() {
	applog.InitLogger(service)
	applog.ConfigureFromEnv()
	if err := run(); err != nil {
		applog.Errorf("%s: stopped: %v", service, err)
		os.Exit(1)
	}
}

func run() error {
	ctx := context.Background()

	cfg, err := svcruntime.ConfigFromEnv(service, os.Getenv)
	if err != nil {
		return err
	}
	srv, err := svcruntime.NewServer(cfg)
	if err != nil {
		return err
	}

	dbCfg, err := db2access.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	if err := dbCfg.Validate(); err != nil {
		return err
	}
	// Names are left unqualified: the host resolves them in DB2_LIBRARY.
	tables, err := db2.NewTables("")
	if err != nil {
		return err
	}

	// The service only reads, so no table is passed to Open as written.
	var store svcruntime.Holder[*db2access.Store]
	store.Start(ctx, func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{}, dbCfg)
	}, 5*time.Second,
		svcruntime.WithPermanentErrors(isAuthError),
		svcruntime.WithOnPermanent(srv.Fail))
	srv.OnShutdownNamed("db2", store.Close)

	areaLibrary := os.Getenv("DATA_AREA_LIBRARY_NWCOMP")
	if areaLibrary == "" {
		areaLibrary = db2.DefaultAreaLib
	}
	repo := db2.NewRepository(&store, tables, areaLibrary)
	srv.SetReadiness(repo.Ping)

	invoices := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nw620r_invoices_total",
		Help: "Invoice requests by outcome.",
	}, []string{"status"})
	if err := srv.Registry().Register(invoices); err != nil {
		return err
	}

	dir := os.Getenv("NW620R_OUTPUT_DIR")
	if dir == "" {
		return errors.New("NW620R_OUTPUT_DIR must name the spool directory")
	}
	printer := output.FilePrinter{Dir: dir, LogLines: os.Getenv("NW620R_LOG_OUTPUT") == "true"}

	nw620r.Build(srv.GRPC(), repo, printer, invoices)
	return srv.Run(ctx)
}

// isAuthError reports a rejected sign-on (SQLSTATE class 28): retrying cannot fix it.
func isAuthError(err error) bool {
	var dbErr *db2access.Error
	return errors.As(err, &dbErr) && len(dbErr.SQLState) >= 2 && dbErr.SQLState[:2] == "28"
}
