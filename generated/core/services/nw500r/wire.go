// Package nw500r wires the NW500R code table maintenance service.
package nw500r

import (
	"context"
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"

	"milton_prism/core/services/nw500r/application"
	grpchandlers "milton_prism/core/services/nw500r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw500r/infrastructure/repositories"
	"milton_prism/core/services/nw500r/screens"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw500r/v1"
	"milton_prism/pkg/screenstate"
)

// Deps are what the composition needs from the bootstrap.
type Deps struct {
	Store  *svcruntime.Holder[*db2access.Store]
	Table  db2access.Table
	Mode   db2access.CommitMode
	Screen screenstate.Config
}

// Build is the single composition point: repository, application, handlers, readiness and counters.
func Build(srv *svcruntime.Server, d Deps) error {
	repo := repositories.NewDb2CodeRepository(d.Store, d.Mode, d.Table)
	app := application.NewService(repo)

	calls := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nw500r_screen_calls_total",
		Help: "Screen calls of the NW500R service by rpc.",
	}, []string{"rpc"})
	if err := srv.Registry().Register(calls); err != nil {
		return fmt.Errorf("register screen call counter: %w", err)
	}
	screen, err := grpchandlers.NewScreenHandler(app, d.Screen, screens.Descriptor, calls)
	if err != nil {
		return err
	}
	pb.RegisterNw500RServiceServer(srv.GRPC(), grpchandlers.NewProgramHandler(app))
	pb.RegisterNw500RScreenServer(srv.GRPC(), screen)

	// Readiness pings the table: a static answer would hide an unreachable Db2.
	srv.SetReadiness(func(ctx context.Context) error {
		if err := d.Store.Ready(ctx); err != nil {
			return err
		}
		if err := repo.Ping(ctx); err != nil {
			return errors.New("CODTBL is not readable")
		}
		return nil
	})
	return nil
}
