// Package grpc_handlers maps the wire messages of Nw400rService and Nw400rScreen to the
// application's types and back. It holds no business rule.
package grpc_handlers

import (
	"context"
	"errors"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"milton_prism/core/services/nw400r/application"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw400r/v1"
	"milton_prism/pkg/screenstate/screengrpc"
)

const statusOK = "OK"

// Handler serves both services of the contract.
type Handler struct {
	pb.UnimplementedNw400RServiceServer
	pb.UnimplementedNw400RScreenServer
	app        *application.Service
	descriptor *pb.ScreenDescriptor
	calls      *prometheus.CounterVec
}

// New builds the handler; descriptor is the embedded protojson of ScreenDescriptor.
// calls counts the calls per rpc (register it on the server's registry).
func New(app *application.Service, descriptor []byte, calls *prometheus.CounterVec) (*Handler, error) {
	d := &pb.ScreenDescriptor{}
	if err := protojson.Unmarshal(descriptor, d); err != nil {
		return nil, err
	}
	return &Handler{app: app, descriptor: d, calls: calls}, nil
}

// NewCalls is the counter of screen calls per rpc.
func NewCalls() *prometheus.CounterVec {
	return prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nw400r_screen_calls_total", Help: "Calls of the NW400R rpcs.",
	}, []string{"rpc"})
}

func (h *Handler) count(rpc string) {
	if h.calls != nil {
		h.calls.WithLabelValues(rpc).Inc()
	}
}

// fail maps an application error: a display-station refusal keeps its detail, any
// other error goes through the runtime's mapping.
func fail(err error) error {
	var r *application.RefusedError
	if errors.As(err, &r) {
		return screengrpc.Refused(r.Refusal, r.Sealed)
	}
	return svcruntime.StatusError(err)
}

func keyOf(k pb.Nw400RKey) (application.Key, error) {
	switch k {
	case pb.Nw400RKey_NW400R_KEY_ENTER:
		return application.KeyEnter, nil
	case pb.Nw400RKey_NW400R_KEY_CF03:
		return application.KeyCF03, nil
	case pb.Nw400RKey_NW400R_KEY_CF12:
		return application.KeyCF12, nil
	case pb.Nw400RKey_NW400R_KEY_ROLLUP:
		return application.KeyRollUp, nil
	case pb.Nw400RKey_NW400R_KEY_CF06:
		return application.KeyCF06, nil
	}
	return 0, domainerr.New(domainerr.InvalidArgument, "key is not one of the keys of the screen: Enter, F3, F12, Roll up, F6")
}

// Nw400R is the program rpc: the program is interactive and has no caller-visible
// parameters, so it answers whether the files it works on are reachable.
func (h *Handler) Nw400R(ctx context.Context, _ *pb.Nw400RRequest) (*pb.Nw400RResponse, error) {
	h.count("Nw400r")
	if err := h.app.Ping(ctx); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return &pb.Nw400RResponse{Status: statusOK}, nil
}

// DescribeScreen returns the platform's descriptor unchanged.
func (h *Handler) DescribeScreen(context.Context, *pb.Nw400RDescribeScreenRequest) (*pb.ScreenDescriptor, error) {
	h.count("DescribeScreen")
	return proto.Clone(h.descriptor).(*pb.ScreenDescriptor), nil
}

// ---- format mappers ------------------------------------------------------------------

func sflctlOf(o application.Outcome) *pb.Nw400RSflctlResponse {
	l := o.List
	return &pb.Nw400RSflctlResponse{Status: statusOK, Message: l.Message, Next: o.Next, C1Pos: l.C1pos, PageToken: l.PageToken,
		Ind_31: l.Ind31, Ind_32: l.Ind32, Ind_33: l.Ind33, Ind_34: l.Ind34, ScreenState: o.State}
}

func dtlrecOf(o application.Outcome) *pb.Nw400RDtlrecResponse {
	d := o.Detail
	return &pb.Nw400RDtlrecResponse{Status: statusOK, Message: d.Message, Next: o.Next, D1Mode: d.Mode, D1Prd: d.Prd, D1Name: d.Name,
		D1Sup: d.Sup, D1Catg: d.Catg, D1Qpu: d.Qpu, D1Pric: d.Pric, D1Stck: d.Stck, D1Onor: d.Onor, D1Rolv: d.Rolv, D1Disc: d.Disc,
		D1Supn: d.Supn, D1Catn: d.Catn, D1Msg: d.Msg, Ind_40: d.Ind40, Ind_41: d.Ind41, Ind_51: d.Ind51, Ind_52: d.Ind52,
		Ind_53: d.Ind53, Ind_54: d.Ind54, Ind_55: d.Ind55, ScreenState: o.State}
}

func dltrecOf(o application.Outcome) *pb.Nw400RDltrecResponse {
	d := o.Delete
	return &pb.Nw400RDltrecResponse{Status: statusOK, Message: d.Message, Next: o.Next, D2Prd: d.Prd, D2Name: d.Name, D2Conf: d.Conf, ScreenState: o.State}
}

func fmt01Of(o application.Outcome) *pb.Nw400RFmt01Response {
	return &pb.Nw400RFmt01Response{Status: statusOK, Message: o.List.Message, Next: o.Next, Msglin: o.List.Message, ScreenState: o.State}
}

// shownOf is the format the program writes next, when it is not the rpc's own.
func shownOf(o application.Outcome) *pb.Nw400RShown {
	switch o.Next {
	case application.ScreenList:
		return &pb.Nw400RShown{Sflctl: sflctlOf(o)}
	case application.ScreenDetail:
		return &pb.Nw400RShown{Dtlrec: dtlrecOf(o)}
	case application.ScreenDelete:
		return &pb.Nw400RShown{Dltrec: dltrecOf(o)}
	}
	return nil
}

// ---- rpcs ----------------------------------------------------------------------------

// Fmt01 is the key pressed while FMT01 overlays the list.
func (h *Handler) Fmt01(ctx context.Context, req *pb.Nw400RFmt01Request) (*pb.Nw400RFmt01Response, error) {
	h.count("Fmt01")
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	o, err := h.app.Fmt01(ctx, key, req.GetScreenState())
	if err != nil {
		return nil, fail(err)
	}
	if o.Next == application.ScreenList {
		r := fmt01Of(o)
		r.Shown = shownOf(o)
		return r, nil
	}
	return &pb.Nw400RFmt01Response{Status: statusOK, Next: o.Next, ScreenState: o.State, Shown: shownOf(o)}, nil
}

// Sflctl is the key pressed on the subfile control format.
func (h *Handler) Sflctl(ctx context.Context, req *pb.Nw400RSflctlRequest) (*pb.Nw400RSflctlResponse, error) {
	h.count("Sflctl")
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	o, err := h.app.Sflctl(ctx, key, req.GetC1Pos(), req.GetScreenState())
	if err != nil {
		return nil, fail(err)
	}
	if o.Next == application.ScreenList {
		return sflctlOf(o), nil
	}
	return &pb.Nw400RSflctlResponse{Status: statusOK, Next: o.Next, ScreenState: o.State, Shown: shownOf(o)}, nil
}

// Sflrec shows a page of the subfile or acts on its changed rows.
func (h *Handler) Sflrec(ctx context.Context, req *pb.Nw400RSflrecRequest) (*pb.Nw400RSflrecResponse, error) {
	h.count("Sflrec")
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	in := application.SflrecIn{PageToken: req.GetPageToken(), State: req.GetScreenState(), Key: key}
	for _, r := range req.GetRows() {
		in.Rows = append(in.Rows, application.RowIn{Prd: r.GetS1Prd(), Opt: r.GetS1Opt()})
	}
	out, err := h.app.Sflrec(ctx, in)
	if err != nil {
		return nil, fail(err)
	}
	resp := &pb.Nw400RSflrecResponse{Status: statusOK, Message: out.Message, PageSize: 12, NextPageToken: out.NextPageToken,
		EndOfList: out.EndOfList, Next: out.Outcome.Next, ScreenState: out.Outcome.State}
	for _, r := range out.Rows {
		resp.Rows = append(resp.Rows, &pb.Nw400RSflrecRow{S1Prd: r.Prd, S1Name: r.Name, S1Pric: r.Pric, S1Stck: r.Stck, S1Disc: r.Disc})
	}
	if out.Outcome.Next != application.ScreenList {
		resp.Shown = shownOf(out.Outcome)
	}
	return resp, nil
}

// Dtlrec is the key pressed on the detail format.
func (h *Handler) Dtlrec(ctx context.Context, req *pb.Nw400RDtlrecRequest) (*pb.Nw400RDtlrecResponse, error) {
	h.count("Dtlrec")
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	o, err := h.app.Dtlrec(ctx, application.DetailIn{Key: key, Name: req.GetD1Name(), Sup: req.GetD1Sup(), Catg: req.GetD1Catg(),
		Qpu: req.GetD1Qpu(), Pric: req.GetD1Pric(), Stck: req.GetD1Stck(), Onor: req.GetD1Onor(), Rolv: req.GetD1Rolv(),
		Disc: req.GetD1Disc(), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	if o.Next == application.ScreenDetail {
		return dtlrecOf(o), nil
	}
	return &pb.Nw400RDtlrecResponse{Status: statusOK, Next: o.Next, ScreenState: o.State, Shown: shownOf(o)}, nil
}

// Dltrec is the key pressed on the delete confirmation format.
func (h *Handler) Dltrec(ctx context.Context, req *pb.Nw400RDltrecRequest) (*pb.Nw400RDltrecResponse, error) {
	h.count("Dltrec")
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	o, err := h.app.Dltrec(ctx, key, req.GetD2Conf(), req.GetScreenState())
	if err != nil {
		return nil, fail(err)
	}
	if o.Next == application.ScreenDelete {
		return dltrecOf(o), nil
	}
	return &pb.Nw400RDltrecResponse{Status: statusOK, Next: o.Next, ScreenState: o.State, Shown: shownOf(o)}, nil
}
