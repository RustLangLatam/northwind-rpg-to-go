package grpchandlers

import (
	"context"

	"go.opentelemetry.io/otel"

	"milton_prism/core/services/nw520r/application"
	"milton_prism/core/shared/svcruntime"
	nw520rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw520r/v1"
)

// Program serves Nw520rService, the program's *ENTRY PLIST interface.
type Program struct {
	nw520rv1.UnimplementedNw520RServiceServer
	svc *application.Service
}

var _ nw520rv1.Nw520RServiceServer = (*Program)(nil)

// NewProgram builds the handler.
func NewProgram(svc *application.Service) *Program { return &Program{svc: svc} }

// Nw520R runs the program as far as it can without a display station: CHAIN of the
// customer and the load of the subfile, which is the first screen. The dialog itself is
// served by Nw520rScreen, one key press per call.
//
// PORT-NOTE: [The program rpc performs the program's start and reports its status] NW520R is
// interactive and never ends without a key; the rpc reads the same files as the first screen
// and answers OK with PCUST as the program holds it (5 characters).
func (p *Program) Nw520R(ctx context.Context, req *nw520rv1.Nw520RRequest) (*nw520rv1.Nw520RResponse, error) {
	ctx, span := otel.Tracer("nw520r/grpc").Start(ctx, "nw520r.Service/Nw520r")
	defer span.End()
	out, err := p.svc.Start(ctx, req.GetPcust())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return &nw520rv1.Nw520RResponse{Status: statusOK, Pcust: out.State.PCust}, nil
}
