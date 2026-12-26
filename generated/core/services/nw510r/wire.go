// Package nw510r is the composition root of the NW510R port (employee territories):
// the one place that builds repository, application and handlers and registers them.
package nw510r

import (
	_ "embed" // the screen descriptor is embedded

	"milton_prism/core/services/nw510r/application"
	grpchandlers "milton_prism/core/services/nw510r/infrastructure/grpc_handlers"
	"milton_prism/core/services/nw510r/infrastructure/repositories"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw510r/v1"
	"milton_prism/pkg/screenstate"
)

// descriptor is the screen descriptor the platform derived from the DDS: served unchanged.
//
//go:embed screens/nw510r.descriptor.json
var descriptor []byte

// PORT-NOTE: [EMPMST and CODTBL are read through the shared Db2 tables, not through peer RPCs]
// NW510R opens EMPMST (owned by NW200R) and CODTBL (owned by NW500R) as input files and
// no program of those services is called from its source: neither peer exposes a lookup
// RPC, so the port reads the same tables with db2access exactly as the RPG file I/O does.
// No peer client is generated because the ported logic never invokes a peer.
//
// PORT-NOTE: [Subfile rows are not cut at SFLSIZ(100)] SFLSIZ(0100) is larger than SFLPAG(0012),
// so the display file extends the subfile as records are written; the port loads every
// territory of the employee (at most 9999, the RRN 4,0 limit). Unverified on the host.
//
// PORT-GAP: [The program's LR setting ends the run but no job state persists] the RPG
// program ends with LR on (nw510r.rpgle:53); a stateless service cannot keep its fields, so
// the sealed screen_state carries H1NAME and S1DESC between key presses and a call made after
// the program ended starts it again.
//
// Build registers Nw510rService and Nw510rScreen on srv and returns the repository, whose
// Ping is the readiness query.
func Build(srv *svcruntime.Server, store *svcruntime.Holder[*db2access.Store], tables repositories.Tables, state screenstate.Config) (*repositories.DB2, error) {
	repo := repositories.NewDB2(store, tables)
	svc, err := application.NewService(repo, state, descriptor)
	if err != nil {
		return nil, err
	}
	screens, err := grpchandlers.NewScreenHandler(svc, descriptor)
	if err != nil {
		return nil, err
	}
	pb.RegisterNw510RServiceServer(srv.GRPC(), grpchandlers.NewProgramHandler(svc))
	pb.RegisterNw510RScreenServer(srv.GRPC(), screens)
	return repo, nil
}
