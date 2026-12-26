// Package nw190r is the customer selection window (NW190R) service.
package nw190r

import (
	"fmt"

	"google.golang.org/grpc"

	"milton_prism/core/services/nw190r/application"
	grpchandlers "milton_prism/core/services/nw190r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw190r/ports"
	"milton_prism/core/services/nw190r/screens"
	nw190rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw190r/v1"
	"milton_prism/pkg/screenstate"
)

// Build wires the application and registers the program and screen services on server.
func Build(server grpc.ServiceRegistrar, repo ports.CustomerRepository, state screenstate.Config) error {
	formats, err := screenstate.FormatsFromDescriptor(screens.Descriptor)
	if err != nil {
		return fmt.Errorf("nw190r: screen formats: %w", err)
	}
	app := application.New(repo, formats)
	handler := grpchandlers.New(app, state)
	nw190rv1.RegisterNw190RServiceServer(server, handler)
	nw190rv1.RegisterNw190RScreenServer(server, handler.ScreenServer())
	return nil
}
