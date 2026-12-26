package grpc_handlers

import (
	"context"

	"milton_prism/core/services/nw610r/application"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw610r/v1"
)

// ProgramHandler serves Nw610rService.
type ProgramHandler struct {
	pb.UnimplementedNw610RServiceServer
	svc *application.Service
}

// NewProgramHandler builds the handler.
func NewProgramHandler(svc *application.Service) *ProgramHandler { return &ProgramHandler{svc: svc} }

// Nw610R is the program's call interface. NW610R is interactive and has no *ENTRY
// parameters: the work is done by Nw610rScreen. The call answers whether the program
// can run, which is whether its files answer.
//
// PORT-NOTE: [The program rpc reports readiness because the program has no parameters] The
// RPG program takes no parameters and returns none; its whole behaviour is the screen
// service. The rpc pings the datastore and answers READY, so a caller learns the order
// inquiry can be opened.
func (h *ProgramHandler) Nw610R(ctx context.Context, _ *pb.Nw610RRequest) (*pb.Nw610RResponse, error) {
	ctx, span := tracer.Start(ctx, "nw610r.Nw610r")
	defer span.End()
	if err := h.svc.Ping(ctx); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return &pb.Nw610RResponse{Status: "READY"}, nil
}
