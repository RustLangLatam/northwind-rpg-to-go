package grpchandlers

import (
	"context"

	"milton_prism/core/services/nw600r/application"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw600r/v1"
)

// ProgramHandler is Nw600rService, the program's own rpc.
//
// PORT-NOTE: [The program rpc starts the program; the work is in the screen service] NW600R
// is an interactive program with no *ENTRY parameters: everything it does happens in its
// screens, so Nw600r runs the program's start (NEWORD) and reports it ready. The order
// entry itself is Nw600rScreen.
type ProgramHandler struct {
	pb.UnimplementedNw600RServiceServer
	svc *application.Service
}

// NewProgramHandler builds the handler.
func NewProgramHandler(svc *application.Service) *ProgramHandler { return &ProgramHandler{svc: svc} }

// Nw600R starts the program.
func (h *ProgramHandler) Nw600R(ctx context.Context, _ *pb.Nw600RRequest) (*pb.Nw600RResponse, error) {
	_, span := tracer.Start(ctx, "Nw600rService.Nw600r")
	defer span.End()
	if _, err := h.svc.Start(); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return &pb.Nw600RResponse{Status: statusOK}, nil
}
