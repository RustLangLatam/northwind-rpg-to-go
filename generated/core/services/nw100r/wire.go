// Package nw100r is the composition point of the NW100R service: the one place that
// builds the graph of repository, application and handlers and registers it.
package nw100r

import (
	"context"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"

	"milton_prism/core/services/nw100r/application"
	grpchandlers "milton_prism/core/services/nw100r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw100r/infrastructure/platform"
	"milton_prism/core/services/nw100r/infrastructure/repositories"
	"milton_prism/core/services/nw100r/screens"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw100r/v1"
	"milton_prism/pkg/screenstate"
)

// Deps are what the service needs from its bootstrap.
type Deps struct {
	Store    *svcruntime.Holder[*db2access.Store]
	DB2      db2access.Config
	Screen   screenstate.Config
	Clock    svcruntime.Clock
	Registry prometheus.Registerer
}

// WrittenTables are the tables the service writes: Open checks that each is journaled
// under a commit mode above *NONE.
func WrittenTables(schema string) ([]db2access.Table, error) {
	t, err := repositories.NewCusmstTable(schema)
	if err != nil {
		return nil, err
	}
	return []db2access.Table{t}, nil
}

// Build registers the program and screen services on reg and returns the readiness
// check: the store is connected and answers a read.
func Build(reg grpc.ServiceRegistrar, d Deps) (func(context.Context) error, error) {
	table, err := repositories.NewCusmstTable(d.DB2.Library)
	if err != nil {
		return nil, err
	}
	repo := repositories.NewDB2CustomerRepository(d.Store, table, d.DB2.CommitMode)
	svc, err := application.New(repo, platform.CallerUser{}, d.Clock, d.Screen, screens.Descriptor)
	if err != nil {
		return nil, err
	}
	calls := grpchandlers.NewCallCounter()
	if err := d.Registry.Register(calls); err != nil {
		return nil, fmt.Errorf("nw100r: register metrics: %w", err)
	}
	screen, err := grpchandlers.NewScreenHandler(svc, screens.Descriptor, calls)
	if err != nil {
		return nil, fmt.Errorf("nw100r: screen descriptor: %w", err)
	}
	pb.RegisterNw100RScreenServer(reg, screen)
	pb.RegisterNw100RServiceServer(reg, grpchandlers.NewProgramHandler(svc))
	return func(ctx context.Context) error {
		if err := d.Store.Ready(ctx); err != nil {
			return err
		}
		return repo.Ping(ctx)
	}, nil
}
