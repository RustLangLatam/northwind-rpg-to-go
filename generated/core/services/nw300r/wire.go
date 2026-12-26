// Package nw300r is the composition root of the supplier maintenance service: the one
// place that builds the repository, the program and the handler and registers them.
package nw300r

import (
	"context"

	"milton_prism/core/services/nw300r/application"
	grpchandlers "milton_prism/core/services/nw300r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw300r/infrastructure/repositories"
	"milton_prism/core/services/nw300r/screens"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw300r/v1"
	"milton_prism/pkg/screenstate"
)

// Tables are the tables the service writes, in the schema DB2_LIBRARY names, for
// db2access.Open (the journaling check).
func Tables(schema string) ([]db2access.Table, error) {
	t, err := repositories.SupplierTable(schema)
	if err != nil {
		return nil, err
	}
	return []db2access.Table{t}, nil
}

// Build registers Nw300rService and Nw300rScreen on the runtime's gRPC server and gives
// it the readiness check of the store.
func Build(srv *svcruntime.Server, holder *svcruntime.Holder[*db2access.Store], cfg db2access.Config, ss screenstate.Config) error {
	table, err := repositories.SupplierTable(cfg.Library)
	if err != nil {
		return err
	}
	repo := repositories.NewDb2SupplierRepository(holder, table, cfg.CommitMode)
	svc, err := application.NewService(repo, screens.Descriptor)
	if err != nil {
		return err
	}
	h, err := grpchandlers.NewHandler(svc, ss, screens.Descriptor)
	if err != nil {
		return err
	}
	pb.RegisterNw300RServiceServer(srv.GRPC(), h)
	pb.RegisterNw300RScreenServer(srv.GRPC(), h)
	srv.SetReadiness(func(ctx context.Context) error {
		if err := holder.Ready(ctx); err != nil {
			return err
		}
		return repo.Ping(ctx)
	})
	return nil
}
