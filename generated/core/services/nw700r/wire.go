// Package nw700r is the composition root of the NW700R service.
package nw700r

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"

	"milton_prism/core/services/nw700r/application"
	"milton_prism/core/services/nw700r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw700r/infrastructure/reportout"
	"milton_prism/core/services/nw700r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	nw700rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw700r/v1"
)

// Deps are the outside pieces the service is built from.
type Deps struct {
	Store     *svcruntime.Holder[*db2access.Store]
	Table     db2access.Table
	JobCCSID  int
	OutputDir string
	LogLines  bool
	Clock     svcruntime.Clock
}

// BuildNw700rServer builds repository, collator, writer, application and handler, and
// registers the handler on the gRPC server. It returns the readiness check of the store.
func BuildNw700rServer(d Deps, grpcServer grpc.ServiceRegistrar, reg prometheus.Registerer) (ready func(context.Context) error, err error) {
	repo := repositories.NewCustomerRepository(d.Store, d.Table)
	collator, err := repositories.NewCollator(d.Table, d.JobCCSID)
	if err != nil {
		return nil, err
	}
	out, err := reportout.NewFileWriter(d.OutputDir, d.Clock, d.LogLines)
	if err != nil {
		return nil, err
	}
	h, err := grpc_handlers.NewHandler(application.NewService(repo, collator, out, d.Clock), reg)
	if err != nil {
		return nil, err
	}
	nw700rv1.RegisterNw700RServiceServer(grpcServer, h)
	return repo.Ready, nil
}
