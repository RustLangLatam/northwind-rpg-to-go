// Package grpchandlers maps the wire messages of Nw510rService and Nw510rScreen to the
// application's domain types and back. It holds no business rule.
package grpchandlers

import (
	"context"
	"errors"

	"google.golang.org/protobuf/encoding/protojson"

	"milton_prism/core/services/nw510r/application"
	"milton_prism/core/services/nw510r/domain"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw510r/v1"
	"milton_prism/pkg/screenstate/screengrpc"
)

// ProgramHandler serves Nw510RService.
type ProgramHandler struct {
	pb.UnimplementedNw510RServiceServer
	svc *application.Service
}

// NewProgramHandler builds the handler.
func NewProgramHandler(svc *application.Service) *ProgramHandler { return &ProgramHandler{svc: svc} }

// Nw510R runs the program up to its first screen and echoes PEMP.
func (h *ProgramHandler) Nw510R(ctx context.Context, req *pb.Nw510RRequest) (*pb.Nw510RResponse, error) {
	status, err := h.svc.Program(ctx, req.GetPemp())
	if err != nil {
		return nil, fail(err)
	}
	return &pb.Nw510RResponse{Status: status, Pemp: req.GetPemp()}, nil
}

// ScreenHandler serves Nw510RScreen.
type ScreenHandler struct {
	pb.UnimplementedNw510RScreenServer
	svc        *application.Service
	descriptor *pb.ScreenDescriptor
}

// NewScreenHandler builds the handler; descriptor is the embedded protojson descriptor,
// served unchanged by DescribeScreen.
func NewScreenHandler(svc *application.Service, descriptor []byte) (*ScreenHandler, error) {
	d := &pb.ScreenDescriptor{}
	if err := protojson.Unmarshal(descriptor, d); err != nil {
		return nil, err
	}
	return &ScreenHandler{svc: svc, descriptor: d}, nil
}

// fail answers a refused read with its sealed state, everything else through StatusError.
func fail(err error) error {
	var ref *application.Refused
	if errors.As(err, &ref) {
		return screengrpc.Refused(ref.Refusal, ref.Sealed)
	}
	return svcruntime.StatusError(err)
}

func keyName(k pb.Nw510RKey) string {
	switch k {
	case pb.Nw510RKey_NW510R_KEY_CF03:
		return domain.KeyCF03
	case pb.Nw510RKey_NW510R_KEY_CF06:
		return domain.KeyCF06
	case pb.Nw510RKey_NW510R_KEY_CF12:
		return domain.KeyCF12
	}
	return domain.KeyEnter
}

// DescribeScreen returns the descriptor the platform derived from the DDS.
func (h *ScreenHandler) DescribeScreen(context.Context, *pb.Nw510RDescribeScreenRequest) (*pb.ScreenDescriptor, error) {
	return h.descriptor, nil
}

func sflctl(o domain.Outcome) *pb.Nw510RSflctlResponse {
	return &pb.Nw510RSflctlResponse{
		Status: o.Status, Message: o.Message, Next: o.Next, H1Key: o.H1Key, H1Name: o.H1Name,
		PageToken: o.PageToken,
		Ind_31:    o.SubfileDisplay, Ind_32: o.SubfileDisplayCtl, Ind_33: o.SubfileClear, Ind_34: o.SubfileEnd,
		ReturnPemp: o.ReturnPemp, ScreenState: o.State,
	}
}

func addrec(o domain.Outcome) *pb.Nw510RAddrecResponse {
	return &pb.Nw510RAddrecResponse{
		Status: o.Status, Message: o.Message, Next: o.Next, A1Code: o.A1Code,
		Ind_51: o.CodeNotFound, Ind_52: o.AlreadyAssigned,
		ReturnPemp: o.ReturnPemp, ScreenState: o.State,
	}
}

func fmt01(o domain.Outcome) *pb.Nw510RFmt01Response {
	return &pb.Nw510RFmt01Response{
		Status: o.Status, Message: o.Message, Next: o.Next, Msglin: o.MsgLin,
		ReturnPemp: o.ReturnPemp, ScreenState: o.State,
	}
}

// shown is the format the program writes next when it is not the rpc's own.
func shown(o domain.Outcome) *pb.Nw510RShown {
	switch o.Next {
	case domain.ScreenSflctl:
		return &pb.Nw510RShown{Sflctl: sflctl(o)}
	case domain.ScreenAddrec:
		return &pb.Nw510RShown{Addrec: addrec(o)}
	}
	return nil
}

func rowsOut(p *domain.Page) []*pb.Nw510RSflrecRow {
	if p == nil {
		return nil
	}
	out := make([]*pb.Nw510RSflrecRow, 0, len(p.Rows))
	for _, r := range p.Rows {
		out = append(out, &pb.Nw510RSflrecRow{S1Opt: r.Opt, S1Code: r.Code, S1Desc: r.Desc})
	}
	return out
}

// Fmt01 handles the key pressed while FMT01 is shown: the program reads SFLCTL.
func (h *ScreenHandler) Fmt01(ctx context.Context, req *pb.Nw510RFmt01Request) (*pb.Nw510RFmt01Response, error) {
	o, err := h.svc.Control(ctx, application.ControlInput{Pemp: req.GetPemp(), Key: keyName(req.GetKey()), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	resp := fmt01(o)
	resp.Shown = shown(o)
	return resp, nil
}

// Sflctl handles a key on the subfile control.
func (h *ScreenHandler) Sflctl(ctx context.Context, req *pb.Nw510RSflctlRequest) (*pb.Nw510RSflctlResponse, error) {
	o, err := h.svc.Control(ctx, application.ControlInput{Pemp: req.GetPemp(), Key: keyName(req.GetKey()), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	resp := sflctl(o)
	if o.Next == domain.ScreenAddrec {
		resp.Shown = shown(o)
	}
	return resp, nil
}

// Sflrec shows a page of the subfile or acts on the rows the user changed.
func (h *ScreenHandler) Sflrec(ctx context.Context, req *pb.Nw510RSflrecRequest) (*pb.Nw510RSflrecResponse, error) {
	rows := make([]domain.Row, 0, len(req.GetRows()))
	for _, r := range req.GetRows() {
		rows = append(rows, domain.Row{Opt: r.GetS1Opt(), Code: r.GetS1Code(), Desc: r.GetS1Desc()})
	}
	o, err := h.svc.Subfile(ctx, application.SubfileInput{Pemp: req.GetPemp(), Key: keyName(req.GetKey()),
		State: req.GetScreenState(), PageToken: req.GetPageToken(), Rows: rows})
	if err != nil {
		return nil, fail(err)
	}
	resp := &pb.Nw510RSflrecResponse{
		Status: o.Status, Message: o.Message, Rows: rowsOut(o.Page), PageSize: domain.PageSize,
		Next: o.Next, ReturnPemp: o.ReturnPemp, ScreenState: o.State,
	}
	if o.Page != nil {
		resp.NextPageToken, resp.EndOfList = o.Page.NextToken, o.Page.End
	}
	if o.Loaded || o.Next != domain.ScreenSflctl {
		resp.Shown = shown(o)
	}
	return resp, nil
}

// Addrec handles a key on the add screen.
func (h *ScreenHandler) Addrec(ctx context.Context, req *pb.Nw510RAddrecRequest) (*pb.Nw510RAddrecResponse, error) {
	o, err := h.svc.Add(ctx, application.AddInput{Pemp: req.GetPemp(), Key: keyName(req.GetKey()),
		State: req.GetScreenState(), A1Code: req.GetA1Code()})
	if err != nil {
		return nil, fail(err)
	}
	resp := addrec(o)
	if o.Next == domain.ScreenSflctl {
		resp.Shown = shown(o)
	}
	return resp, nil
}
