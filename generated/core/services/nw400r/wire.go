// Package nw400r composes the service: repository, application, handler, registration.
package nw400r

import (
	"context"
	"errors"

	"google.golang.org/grpc"

	"github.com/prometheus/client_golang/prometheus"
	"milton_prism/core/services/nw400r/application"
	"milton_prism/core/services/nw400r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw400r/infrastructure/repositories"
	"milton_prism/core/services/nw400r/screens"
	"milton_prism/pkg/db2access"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw400r/v1"
	"milton_prism/pkg/screenstate"
)

// Deps is what Build needs from the bootstrap.
type Deps struct {
	Store           repositories.StoreSource
	Tables          repositories.Tables
	DB2             db2access.Config
	DataAreaLibrary string
	ScreenState     screenstate.Config
	Registry        prometheus.Registerer
}

// Built is the composed service.
type Built struct {
	// Ready is the readiness check: the store answers a query.
	Ready func(context.Context) error
}

// Build is the one place that constructs the graph and registers both services.
func Build(reg grpc.ServiceRegistrar, d Deps) (*Built, error) {
	repo, err := repositories.New(d.Store, d.Tables, d.DB2, d.DataAreaLibrary)
	if err != nil {
		return nil, err
	}
	app, err := application.New(repo, repo, d.ScreenState, screens.Descriptor)
	if err != nil {
		return nil, err
	}
	calls := grpc_handlers.NewCalls()
	if d.Registry != nil {
		if err := d.Registry.Register(calls); err != nil {
			var are prometheus.AlreadyRegisteredError
			if !errors.As(err, &are) {
				return nil, err
			}
		}
	}
	h, err := grpc_handlers.New(app, screens.Descriptor, calls)
	if err != nil {
		return nil, err
	}
	pb.RegisterNw400RServiceServer(reg, h)
	pb.RegisterNw400RScreenServer(reg, h)
	return &Built{Ready: app.Ping}, nil
}
