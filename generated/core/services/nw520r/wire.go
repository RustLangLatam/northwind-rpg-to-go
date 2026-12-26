// Package nw520r is the composition point of the NW520R service (customer demographic
// types): the one place that builds the graph from the store holder to the handlers.
package nw520r

import (
	_ "embed"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"

	"milton_prism/core/services/nw520r/application"
	grpchandlers "milton_prism/core/services/nw520r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw520r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	nw520rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw520r/v1"
	"milton_prism/pkg/screenstate"
)

// descriptor is the screen descriptor the platform derived from the DDS, served unchanged.
//
//go:embed screens/nw520r.descriptor.json
var descriptor []byte

// Descriptor returns the embedded screen descriptor (protojson of ScreenDescriptor).
func Descriptor() []byte { return append([]byte(nil), descriptor...) }

// PORT-NOTE: [No peer call is made: NW100R and NW500R own the files this service reads] NW520R
// opens CUSMST (owned by NW100R) and CODTBL (owned by NW500R) for input and never calls
// either program (NW100R calls NW520R). Their contracts are screen dialogs with no lookup
// rpc, so the port reads the two tables through db2access, as the RPG program does on the
// shared database (shared_database: true in the boundary spec).
//
// Build registers Nw520rService and Nw520rScreen on srv, sets the readiness check (a ping
// of the store) and registers the service's own counters.
func Build(srv *svcruntime.Server, holder *svcruntime.Holder[*db2access.Store], tables repositories.Tables,
	mode db2access.CommitMode, screenCfg screenstate.Config) error {
	repo := repositories.NewDb2(holder, tables, mode)
	formats, err := screenstate.FormatsFromDescriptor(descriptor)
	if err != nil {
		return fmt.Errorf("nw520r: %w", err)
	}
	app := application.NewService(repo, repo, repo, formats)
	calls := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nw520r_screen_calls_total",
		Help: "Screen rpc calls handled by NW520R, by rpc.",
	}, []string{"rpc"})
	if err := srv.Registry().Register(calls); err != nil {
		return fmt.Errorf("nw520r: %w", err)
	}
	screen, err := grpchandlers.NewScreen(app, screenCfg, descriptor, calls)
	if err != nil {
		return err
	}
	nw520rv1.RegisterNw520RServiceServer(srv.GRPC(), grpchandlers.NewProgram(app))
	nw520rv1.RegisterNw520RScreenServer(srv.GRPC(), screen)
	srv.SetReadiness(repo.Ping)
	return nil
}
