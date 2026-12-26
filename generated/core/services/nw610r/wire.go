// Package nw610r is the composition root of the service: the only place that builds
// the graph repository -> application -> handlers.
package nw610r

import (
	"google.golang.org/grpc"

	"milton_prism/core/services/nw610r/application"
	"milton_prism/core/services/nw610r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw610r/ports"
	"milton_prism/core/services/nw610r/screens"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw610r/v1"
	"milton_prism/pkg/screenstate"
)

// Build creates the application service over the given ports.
func Build(repo ports.OrderRepository, spool ports.SpoolWriter, state screenstate.Config) (*application.Service, error) {
	return application.NewService(application.Deps{Repo: repo, Spool: spool, State: state, Descriptor: screens.Descriptor})
}

// Register adds Nw610rService and Nw610rScreen to the runtime's gRPC server.
func Register(s grpc.ServiceRegistrar, svc *application.Service) {
	pb.RegisterNw610RServiceServer(s, grpc_handlers.NewProgramHandler(svc))
	pb.RegisterNw610RScreenServer(s, grpc_handlers.NewScreenHandler(svc))
}
