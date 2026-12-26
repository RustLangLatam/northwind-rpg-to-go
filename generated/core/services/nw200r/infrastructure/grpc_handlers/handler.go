// Package grpchandlers maps the wire messages of Nw200rScreen and Nw200rService to the
// application's types and back. It holds no business logic.
package grpchandlers

import (
	"context"
	"errors"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/encoding/protojson"

	"milton_prism/core/services/nw200r/application"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw200r/v1"
	"milton_prism/pkg/screenstate/screengrpc"
)

const statusOK = "OK"

// Handler serves Nw200rScreen and Nw200rService.
type Handler struct {
	pb.UnimplementedNw200RScreenServer
	pb.UnimplementedNw200RServiceServer
	app        *application.Service
	descriptor []byte
	calls      *prometheus.CounterVec
}

// NewHandler builds the handler; descriptor is the embedded screen descriptor JSON and
// reg the registry the call counter is registered on.
func NewHandler(app *application.Service, descriptor []byte, reg prometheus.Registerer) (*Handler, error) {
	calls := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nw200r_screen_calls_total",
		Help: "Screen rpc calls of NW200R by rpc.",
	}, []string{"rpc"})
	if err := reg.Register(calls); err != nil {
		return nil, err
	}
	return &Handler{app: app, descriptor: descriptor, calls: calls}, nil
}

func (h *Handler) count(rpc string) { h.calls.WithLabelValues(rpc).Inc() }

func keyOf(k pb.Nw200RKey) string {
	switch k {
	case pb.Nw200RKey_NW200R_KEY_CF03:
		return application.KeyCF03
	case pb.Nw200RKey_NW200R_KEY_CF12:
		return application.KeyCF12
	case pb.Nw200RKey_NW200R_KEY_ROLLUP:
		return application.KeyRollup
	case pb.Nw200RKey_NW200R_KEY_CF06:
		return application.KeyCF06
	}
	return application.KeyEnter
}

// fail answers an error: a display-station refusal carries its sealed state, anything
// else goes through the runtime's status mapping.
func fail(err error) error {
	var ref *application.RefusedError
	if errors.As(err, &ref) {
		return screengrpc.Refused(ref.Refusal, ref.Sealed)
	}
	return svcruntime.StatusError(err)
}

// Nw200r is the program's own rpc: NW200R is interactive (no *ENTRY parameters), its
// work is done through Nw200rScreen.
func (h *Handler) Nw200R(context.Context, *pb.Nw200RRequest) (*pb.Nw200RResponse, error) {
	h.count("Nw200r")
	return &pb.Nw200RResponse{Status: "INTERACTIVE"}, nil
}

// DescribeScreen returns the descriptor the platform derived from the DDS, unchanged.
func (h *Handler) DescribeScreen(context.Context, *pb.Nw200RDescribeScreenRequest) (*pb.ScreenDescriptor, error) {
	h.count("DescribeScreen")
	var d pb.ScreenDescriptor
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(h.descriptor, &d); err != nil {
		return nil, svcruntime.StatusError(domainerr.Wrap(domainerr.Internal, "screen descriptor unreadable", err))
	}
	return &d, nil
}

// Fmt01 is a call on FMT01.
func (h *Handler) Fmt01(ctx context.Context, req *pb.Nw200RFmt01Request) (*pb.Nw200RFmt01Response, error) {
	h.count("Fmt01")
	res, err := h.app.Fmt01(ctx, application.FmtIn{State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	return &pb.Nw200RFmt01Response{Status: statusOK, Message: res.Message, Next: res.Next, Msglin: res.Msglin,
		ScreenState: res.State, Shown: shownOf(res), Call: callOut(res.Call)}, nil
}

// Sflctl is a key on SFLCTL.
func (h *Handler) Sflctl(ctx context.Context, req *pb.Nw200RSflctlRequest) (*pb.Nw200RSflctlResponse, error) {
	h.count("Sflctl")
	res, err := h.app.Sflctl(ctx, application.SflctlIn{Key: keyOf(req.GetKey()), C1Pos: req.GetC1Pos(), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	return sflctlOut(res), nil
}

// Sflrec shows a page of the subfile, or acts on the rows sent with a key.
func (h *Handler) Sflrec(ctx context.Context, req *pb.Nw200RSflrecRequest) (*pb.Nw200RSflrecResponse, error) {
	h.count("Sflrec")
	in := application.SflrecIn{Key: keyOf(req.GetKey()), PageToken: req.GetPageToken(), State: req.GetScreenState()}
	for _, r := range req.GetRows() {
		in.Rows = append(in.Rows, r.GetS1Opt())
	}
	res, page, err := h.app.Sflrec(ctx, in)
	if err != nil {
		return nil, fail(err)
	}
	if page != nil {
		return &pb.Nw200RSflrecResponse{Status: statusOK, Rows: rowsOut(page.Rows), PageSize: 12, EndOfList: true,
			Next: application.FmtSflctl, ScreenState: req.GetScreenState()}, nil
	}
	out := &pb.Nw200RSflrecResponse{Status: statusOK, Message: res.Message, Next: res.Next, ScreenState: res.State,
		Shown: shownOf(res), Call: callOut(res.Call)}
	if res.Sfl != nil {
		out.Rows, out.PageSize, out.EndOfList = rowsOut(res.Sfl.Rows), 12, true
	}
	return out, nil
}

// Dtlrec is a key on DTLREC.
func (h *Handler) Dtlrec(ctx context.Context, req *pb.Nw200RDtlrecRequest) (*pb.Nw200RDtlrecResponse, error) {
	h.count("Dtlrec")
	res, err := h.app.Dtlrec(ctx, application.DtlIn{Key: keyOf(req.GetKey()), Emp: req.GetD1Emp(), BDat: req.GetD1Bdat(),
		HDat: req.GetD1Hdat(), RptTo: req.GetD1Rpto(), Lnam: req.GetD1Lnam(), Fnam: req.GetD1Fnam(), Titl: req.GetD1Titl(),
		Crts: req.GetD1Crts(), Addr: req.GetD1Addr(), City: req.GetD1City(), Regn: req.GetD1Regn(), Post: req.GetD1Post(),
		Cnty: req.GetD1Cnty(), Hphn: req.GetD1Hphn(), Ext: req.GetD1Ext(), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	return dtlrecOut(res), nil
}

// Dltrec is a key on DLTREC.
func (h *Handler) Dltrec(ctx context.Context, req *pb.Nw200RDltrecRequest) (*pb.Nw200RDltrecResponse, error) {
	h.count("Dltrec")
	res, err := h.app.Dltrec(ctx, application.DltIn{Key: keyOf(req.GetKey()), Conf: req.GetD2Conf(), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	return dltrecOut(res), nil
}

// Notrec is a key on NOTREC.
func (h *Handler) Notrec(ctx context.Context, req *pb.Nw200RNotrecRequest) (*pb.Nw200RNotrecResponse, error) {
	h.count("Notrec")
	in := application.NotIn{Key: keyOf(req.GetKey()), State: req.GetScreenState()}
	in.Lines = [10]string{req.GetN01(), req.GetN02(), req.GetN03(), req.GetN04(), req.GetN05(),
		req.GetN06(), req.GetN07(), req.GetN08(), req.GetN09(), req.GetN10()}
	res, err := h.app.Notrec(ctx, in)
	if err != nil {
		return nil, fail(err)
	}
	return notrecOut(res), nil
}

// Resume goes on after the client ran NW510R.
func (h *Handler) Resume(ctx context.Context, req *pb.Nw200RResumeRequest) (*pb.Nw200RResumeResponse, error) {
	h.count("Resume")
	ret := req.GetReturned().GetNw510R()
	if ret == nil {
		return nil, svcruntime.StatusError(domainerr.New(domainerr.InvalidArgument, "returned.nw510r is required: the pemp NW510R handed back"))
	}
	res, err := h.app.Resume(ctx, application.ResumeIn{State: req.GetScreenState(), Pemp: ret.GetPemp()})
	if err != nil {
		return nil, fail(err)
	}
	return &pb.Nw200RResumeResponse{Status: statusOK, Message: res.Message, Next: res.Next, ScreenState: res.State,
		Shown: shownOf(res), Call: callOut(res.Call)}, nil
}

// ---- application results to wire messages ------------------------------------------

func callOut(c *application.Call) *pb.Nw200RCall {
	if c == nil {
		return nil
	}
	return &pb.Nw200RCall{Nw510R: &pb.Nw200RCallNw510R{Pemp: c.Pemp}}
}

func rowsOut(rows []application.PageRow) []*pb.Nw200RSflrecRow {
	out := make([]*pb.Nw200RSflrecRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, &pb.Nw200RSflrecRow{S1Opt: "", S1Emp: r.Emp, S1Lnam: r.Lnam, S1Fnam: r.Fnam, S1Titl: r.Titl})
	}
	return out
}

// shownOf is the format the program shows next, as that format's own response.
func shownOf(res *application.Result) *pb.Nw200RShown {
	if res.Call != nil {
		return nil
	}
	switch res.Next {
	case application.FmtSflctl:
		return &pb.Nw200RShown{Sflctl: sflctlFields(res)}
	case application.FmtDtlrec:
		return &pb.Nw200RShown{Dtlrec: dtlrecFields(res)}
	case application.FmtDltrec:
		return &pb.Nw200RShown{Dltrec: dltrecFields(res)}
	case application.FmtNotrec:
		return &pb.Nw200RShown{Notrec: notrecFields(res)}
	}
	return nil
}

func sflctlFields(res *application.Result) *pb.Nw200RSflctlResponse {
	v := res.Sfl
	return &pb.Nw200RSflctlResponse{Status: statusOK, Message: res.Message, Next: res.Next, C1Pos: v.C1Pos,
		PageToken: v.PageToken, Ind_31: v.Ind31, Ind_32: v.Ind32, Ind_33: v.Ind33, Ind_34: v.Ind34, ScreenState: res.State}
}

func sflctlOut(res *application.Result) *pb.Nw200RSflctlResponse {
	if res.Call == nil && res.Next == application.FmtSflctl {
		return sflctlFields(res)
	}
	return &pb.Nw200RSflctlResponse{Status: statusOK, Message: res.Message, Next: res.Next, ScreenState: res.State,
		Shown: shownOf(res), Call: callOut(res.Call)}
}

func dtlrecFields(res *application.Result) *pb.Nw200RDtlrecResponse {
	v := res.Dtl
	return &pb.Nw200RDtlrecResponse{Status: statusOK, Message: res.Message, Next: res.Next, D1Mode: v.Mode,
		D1Emp: v.Emp, D1Lnam: v.Lnam, D1Fnam: v.Fnam, D1Titl: v.Titl, D1Crts: v.Crts, D1Bdat: v.BDat, D1Hdat: v.HDat,
		D1Addr: v.Addr, D1City: v.City, D1Regn: v.Regn, D1Post: v.Post, D1Cnty: v.Cnty, D1Hphn: v.Hphn, D1Ext: v.Ext,
		D1Rpto: v.RptTo, D1Rpnm: v.Rpnm, D1Msg: v.Msg, Ind_40: v.Ind40, Ind_41: v.Ind41, Ind_51: v.Ind51,
		Ind_52: v.Ind52, Ind_53: v.Ind53, Ind_56: v.Ind56, Ind_57: v.Ind57, Ind_58: v.Ind58, ScreenState: res.State}
}

func dtlrecOut(res *application.Result) *pb.Nw200RDtlrecResponse {
	if res.Call == nil && res.Next == application.FmtDtlrec {
		return dtlrecFields(res)
	}
	return &pb.Nw200RDtlrecResponse{Status: statusOK, Message: res.Message, Next: res.Next, ScreenState: res.State,
		Shown: shownOf(res), Call: callOut(res.Call)}
}

func dltrecFields(res *application.Result) *pb.Nw200RDltrecResponse {
	v := res.Dlt
	return &pb.Nw200RDltrecResponse{Status: statusOK, Message: res.Message, Next: res.Next, D2Emp: v.Emp,
		D2Name: v.Name, D2Conf: v.Conf, ScreenState: res.State}
}

func dltrecOut(res *application.Result) *pb.Nw200RDltrecResponse {
	if res.Call == nil && res.Next == application.FmtDltrec {
		return dltrecFields(res)
	}
	return &pb.Nw200RDltrecResponse{Status: statusOK, Message: res.Message, Next: res.Next, ScreenState: res.State,
		Shown: shownOf(res), Call: callOut(res.Call)}
}

func notrecFields(res *application.Result) *pb.Nw200RNotrecResponse {
	v := res.Not
	return &pb.Nw200RNotrecResponse{Status: statusOK, Message: res.Message, Next: res.Next, N0Emp: v.Emp, N0Name: v.Name,
		N01: v.Lines[0], N02: v.Lines[1], N03: v.Lines[2], N04: v.Lines[3], N05: v.Lines[4], N06: v.Lines[5],
		N07: v.Lines[6], N08: v.Lines[7], N09: v.Lines[8], N10: v.Lines[9], ScreenState: res.State}
}

func notrecOut(res *application.Result) *pb.Nw200RNotrecResponse {
	if res.Call == nil && res.Next == application.FmtNotrec {
		return notrecFields(res)
	}
	return &pb.Nw200RNotrecResponse{Status: statusOK, Message: res.Message, Next: res.Next, ScreenState: res.State,
		Shown: shownOf(res), Call: callOut(res.Call)}
}
