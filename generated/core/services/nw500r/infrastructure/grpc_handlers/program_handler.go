// Package grpchandlers maps the NW500R wire messages to the application and back.
package grpchandlers

import (
	"context"

	"milton_prism/core/services/nw500r/application"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw500r/v1"
)

// ProgramHandler serves Nw500rService: the program call.
type ProgramHandler struct {
	pb.UnimplementedNw500RServiceServer
	svc *application.Service
}

// NewProgramHandler builds the program-call handler.
func NewProgramHandler(svc *application.Service) *ProgramHandler { return &ProgramHandler{svc: svc} }

// Nw500R runs the program's start (title lookup and subfile load) for PTYPE and reports its status.
// PORT-GAP: [The interactive program is driven through the screen API] NW500R is a 5250 program
// that ends only on F3 or F12; the call returns OK once the table is readable, and the maintenance
// itself is done through Nw500rScreen.
func (h *ProgramHandler) Nw500R(ctx context.Context, req *pb.Nw500RRequest) (*pb.Nw500RResponse, error) {
	status, err := h.svc.Status(ctx, req.GetPtype())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return &pb.Nw500RResponse{Status: status, Ptype: req.GetPtype()}, nil
}
