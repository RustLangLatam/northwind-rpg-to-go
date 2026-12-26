package grpc_handlers

import (
	"context"

	"go.opentelemetry.io/otel"

	"milton_prism/core/services/nw490r/application"
	"milton_prism/core/services/nw490r/domain"
	"milton_prism/core/shared/svcruntime"
	nw490rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw490r/v1"
)

// ProgramHandler serves Nw490rService: the program called with its *ENTRY parameter.
type ProgramHandler struct {
	nw490rv1.UnimplementedNw490RServiceServer
	svc *application.Service
}

// NewProgramHandler builds the handler.
func NewProgramHandler(svc *application.Service) *ProgramHandler { return &ProgramHandler{svc: svc} }

// Nw490r runs the program up to its first EXFMT: MOVE *BLANKS W1POS and EXSR LOAD. A
// stateless call has no user to answer the window, so PKEY comes back as it came in
// (the program changes it only when the user selects a row: see Nw490rScreen).
//
// PORT-GAP: [The window cannot be answered inside one program call] The program waits for
// the user at EXFMT W1CTL; the selection is made through the screen service calls, which
// return the chosen PKEY as return_pkey. This call checks the parameter, runs LOAD
// against the product file and echoes PKEY unchanged.
func (h *ProgramHandler) Nw490R(ctx context.Context, req *nw490rv1.Nw490RRequest) (*nw490rv1.Nw490RResponse, error) {
	ctx, span := otel.Tracer("nw490r").Start(ctx, "program.NW490R")
	defer span.End()
	if _, err := domain.ParsePkey(req.GetPkey()); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	if _, err := h.svc.Load(ctx, ""); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return &nw490rv1.Nw490RResponse{Status: statusOK, Pkey: req.GetPkey()}, nil
}
