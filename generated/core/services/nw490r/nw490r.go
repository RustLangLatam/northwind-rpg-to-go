// Package nw490r wires the product selection window service (NW490R).
package nw490r

import (
	_ "embed"
	"fmt"

	"google.golang.org/grpc"

	"milton_prism/core/services/nw490r/application"
	"milton_prism/core/services/nw490r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw490r/ports"
	nw490rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw490r/v1"
	"milton_prism/pkg/screenstate"
)

// Descriptor is the screen descriptor the platform derived from the DDS, served as is.
//
//go:embed screens/nw490r.descriptor.json
var Descriptor []byte

// Register builds repo -> application -> handlers and registers both services.
func Register(g grpc.ServiceRegistrar, repo ports.ProductRepository, cfg screenstate.Config) error {
	svc := application.NewService(repo)
	screen, err := grpc_handlers.NewScreenHandler(svc, cfg, Descriptor)
	if err != nil {
		return fmt.Errorf("nw490r: %w", err)
	}
	nw490rv1.RegisterNw490RServiceServer(g, grpc_handlers.NewProgramHandler(svc))
	nw490rv1.RegisterNw490RScreenServer(g, screen)
	return nil
}
