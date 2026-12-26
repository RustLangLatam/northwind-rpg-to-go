// Package nw200r wires the NW200R service: the one place that builds the graph.
package nw200r

import (
	"context"
	_ "embed" // the screen descriptor is served unchanged
	"fmt"

	"milton_prism/core/services/nw200r/application"
	grpchandlers "milton_prism/core/services/nw200r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw200r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw200r/v1"
	"milton_prism/pkg/screenstate"
)

//go:embed screens/nw200r.descriptor.json
var descriptor []byte

// Deps is what the service needs from the bootstrap.
type Deps struct {
	Store  *svcruntime.Holder[*db2access.Store]
	Tables repositories.Tables
	Mode   db2access.CommitMode
	State  screenstate.Config
}

// Build registers Nw200rScreen and Nw200rService on the runtime's server and sets its
// readiness check (the store is connected and answers a read).
func Build(srv *svcruntime.Server, d Deps) error {
	repo := repositories.NewEmployees(d.Store, d.Tables, d.Mode)
	app, err := application.NewService(repo, d.State, descriptor)
	if err != nil {
		return fmt.Errorf("nw200r: %w", err)
	}
	h, err := grpchandlers.NewHandler(app, descriptor, srv.Registry())
	if err != nil {
		return fmt.Errorf("nw200r: %w", err)
	}
	pb.RegisterNw200RScreenServer(srv.GRPC(), h)
	pb.RegisterNw200RServiceServer(srv.GRPC(), h)
	srv.SetReadiness(func(ctx context.Context) error {
		if err := d.Store.Ready(ctx); err != nil {
			return err
		}
		return repo.Ping(ctx)
	})
	return nil
}
