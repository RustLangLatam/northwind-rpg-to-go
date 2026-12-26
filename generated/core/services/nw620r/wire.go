// Package nw620r is the composition point of the NW620R invoice service.
package nw620r

import (
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"

	"milton_prism/core/services/nw620r/application"
	"milton_prism/core/services/nw620r/infrastructure/db2"
	grpchandlers "milton_prism/core/services/nw620r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw620r/infrastructure/output"
	nw620rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw620r/v1"
)

// PORT-NOTE: [No peer client is dialled] NW620R is called by NW600R (through NW620C) and its source calls no other program, so the port holds no gRPC client; it reads the shared tables itself, as the source does.
// Build wires the repository and the printer into the use case and registers the handler.
func Build(server *grpc.Server, repo *db2.Repository, printer output.FilePrinter, invoices *prometheus.CounterVec) {
	svc := application.NewService(repo, repo, repo, repo, printer)
	nw620rv1.RegisterNw620RServiceServer(server, grpchandlers.NewHandler(svc, invoices))
}
