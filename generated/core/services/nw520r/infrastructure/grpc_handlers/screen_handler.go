// Package grpchandlers is the gRPC adapter: it maps wire messages to the application's
// types, seals and opens the screen state, and returns errors through svcruntime.StatusError.
package grpchandlers

import (
	"context"
	"errors"
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"milton_prism/core/services/nw520r/application"
	"milton_prism/core/services/nw520r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	nw520rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw520r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

const statusOK = "OK"

// Screen serves Nw520rScreen.
type Screen struct {
	nw520rv1.UnimplementedNw520RScreenServer
	svc        *application.Service
	cfg        screenstate.Config
	descriptor *nw520rv1.ScreenDescriptor
	calls      *prometheus.CounterVec // label: rpc
	tracer     trace.Tracer
}

var _ nw520rv1.Nw520RScreenServer = (*Screen)(nil)

// NewScreen builds the handler. descriptor is the embedded screens/nw520r.descriptor.json,
// served unchanged by DescribeScreen.
func NewScreen(svc *application.Service, cfg screenstate.Config, descriptor []byte, calls *prometheus.CounterVec) (*Screen, error) {
	d := &nw520rv1.ScreenDescriptor{}
	if err := protojson.Unmarshal(descriptor, d); err != nil {
		return nil, fmt.Errorf("grpchandlers: the embedded screen descriptor: %w", err)
	}
	return &Screen{svc: svc, cfg: cfg, descriptor: d, calls: calls, tracer: otel.Tracer("nw520r/grpc")}, nil
}

// begin opens a span around the handler and counts the call.
func (h *Screen) begin(ctx context.Context, rpc string) (context.Context, trace.Span) {
	if h.calls != nil {
		h.calls.WithLabelValues(rpc).Inc()
	}
	return h.tracer.Start(ctx, "nw520r.Screen/"+rpc)
}

func finish(span trace.Span, err error) error {
	if err != nil {
		span.SetStatus(codes.Error, "call failed")
	}
	span.End()
	return err
}

func (h *Screen) seal(st application.State) (string, error) {
	s, err := screenstate.Seal(h.cfg, st)
	if err != nil {
		return "", domainerr.Wrap(domainerr.Internal, "Failure_Screen_State_Seal", err)
	}
	return s, nil
}

func (h *Screen) sealToken(t application.PageToken) (string, error) {
	s, err := screenstate.Seal(h.cfg, t)
	if err != nil {
		return "", domainerr.Wrap(domainerr.Internal, "Failure_Page_Token_Seal", err)
	}
	return s, nil
}

// openState returns the program's state; start is true for the empty string, the
// program's start. Any other failure is an error, never the start state.
func (h *Screen) openState(s string) (st application.State, start bool, err error) {
	st, err = screenstate.Open[application.State](h.cfg, s)
	switch {
	case errors.Is(err, screenstate.ErrEmpty):
		return application.State{}, true, nil
	case err != nil:
		return application.State{}, false, domainerr.Wrap(domainerr.InvalidArgument, "Failure_Screen_State_Invalid: the screen_state is not one this service sealed", err)
	case st.Kind != application.KindState:
		return application.State{}, false, domainerr.New(domainerr.InvalidArgument, "Failure_Screen_State_Invalid: the screen_state is not one this service sealed")
	}
	return st, false, nil
}

func (h *Screen) openToken(s string) (application.PageToken, error) {
	t, err := screenstate.Open[application.PageToken](h.cfg, s)
	if err != nil || t.Kind != application.KindPage {
		return application.PageToken{}, domainerr.Wrap(domainerr.InvalidArgument, "Failure_Page_Token_Invalid: the page_token is not one this service sealed", err)
	}
	return t, nil
}

// refused answers a display-station refusal with the state that holds the refused input.
func (h *Screen) refused(st application.State, err error) (error, bool) {
	r, ok := application.IsRefusal(err)
	if !ok {
		return nil, false
	}
	st.Device = r.Device
	sealed, serr := h.seal(st)
	if serr != nil {
		return svcruntime.StatusError(serr), true
	}
	return screengrpc.Refused(r, sealed), true
}

func keyOf(k nw520rv1.Nw520RKey) domain.Key {
	switch k {
	case nw520rv1.Nw520RKey_NW520R_KEY_CF03:
		return domain.KeyCF03
	case nw520rv1.Nw520RKey_NW520R_KEY_CF12:
		return domain.KeyCF12
	case nw520rv1.Nw520RKey_NW520R_KEY_CF06:
		return domain.KeyCF06
	}
	return domain.KeyEnter
}

// ---- Output to wire ----

func (h *Screen) sflctlBody(out application.Output, sealed string) (*nw520rv1.Nw520RSflctlResponse, error) {
	tok, err := h.sealToken(out.Token())
	if err != nil {
		return nil, err
	}
	return &nw520rv1.Nw520RSflctlResponse{
		Status: statusOK, Message: out.Message, Next: domain.ScreenSflctl,
		H1Key: out.Sfl.H1Key, H1Name: out.Sfl.H1Name, PageToken: tok,
		Ind_31: out.Sfl.SubfileDisplay, Ind_32: out.Sfl.SubfileDisplayControl,
		Ind_33: out.Sfl.SubfileClear, Ind_34: out.Sfl.SubfileEnd,
		ScreenState: sealed,
	}, nil
}

func addrecBody(out application.Output, sealed string) *nw520rv1.Nw520RAddrecResponse {
	return &nw520rv1.Nw520RAddrecResponse{
		Status: statusOK, Message: out.Message, Next: domain.ScreenAddrec,
		A1Code: out.Add.A1Code, Ind_51: out.Add.CodeNotFound, Ind_52: out.Add.AlreadyAssigned,
		ScreenState: sealed,
	}
}

func fmt01Body(out application.Output, sealed string) *nw520rv1.Nw520RFmt01Response {
	return &nw520rv1.Nw520RFmt01Response{Status: statusOK, Message: out.Message, Next: domain.ScreenSflctl,
		Msglin: out.MsgLin, ScreenState: sealed}
}

// shown fills the Shown message for the screen the program shows next.
func (h *Screen) shown(out application.Output, sealed string) (*nw520rv1.Nw520RShown, error) {
	switch out.Screen {
	case domain.ScreenSflctl:
		b, err := h.sflctlBody(out, sealed)
		if err != nil {
			return nil, err
		}
		return &nw520rv1.Nw520RShown{Sflctl: b}, nil
	case domain.ScreenAddrec:
		return &nw520rv1.Nw520RShown{Addrec: addrecBody(out, sealed)}, nil
	}
	return nil, nil
}

func (h *Screen) sflctlResponse(out application.Output, sealed string) (*nw520rv1.Nw520RSflctlResponse, error) {
	switch out.Screen {
	case domain.ScreenSflctl:
		return h.sflctlBody(out, sealed)
	case domain.ScreenAddrec:
		sh, err := h.shown(out, sealed)
		if err != nil {
			return nil, err
		}
		return &nw520rv1.Nw520RSflctlResponse{Status: statusOK, Message: out.Message, Next: out.Screen, ScreenState: sealed, Shown: sh}, nil
	}
	return &nw520rv1.Nw520RSflctlResponse{Status: statusOK, Next: domain.ScreenReturn, ReturnPcust: out.ReturnPCust, ScreenState: sealed}, nil
}

func (h *Screen) addrecResponse(out application.Output, sealed string) (*nw520rv1.Nw520RAddrecResponse, error) {
	switch out.Screen {
	case domain.ScreenAddrec:
		return addrecBody(out, sealed), nil
	case domain.ScreenSflctl:
		sh, err := h.shown(out, sealed)
		if err != nil {
			return nil, err
		}
		return &nw520rv1.Nw520RAddrecResponse{Status: statusOK, Message: out.Message, Next: out.Screen, ScreenState: sealed, Shown: sh}, nil
	}
	return &nw520rv1.Nw520RAddrecResponse{Status: statusOK, Next: domain.ScreenReturn, ReturnPcust: out.ReturnPCust, ScreenState: sealed}, nil
}

func (h *Screen) fmt01Response(out application.Output, sealed string) (*nw520rv1.Nw520RFmt01Response, error) {
	if out.Screen == domain.ScreenReturn {
		return &nw520rv1.Nw520RFmt01Response{Status: statusOK, Next: domain.ScreenReturn, ReturnPcust: out.ReturnPCust, ScreenState: sealed}, nil
	}
	sh, err := h.shown(out, sealed)
	if err != nil {
		return nil, err
	}
	r := fmt01Body(out, sealed)
	r.Next, r.Shown = out.Screen, sh
	r.Message = out.Message
	return r, nil
}

func (h *Screen) sflrecResponse(out application.Output, sealed string) (*nw520rv1.Nw520RSflrecResponse, error) {
	r := &nw520rv1.Nw520RSflrecResponse{Status: statusOK, Message: out.Message, PageSize: domain.PageSize, Next: out.Screen, ScreenState: sealed}
	if out.Screen == domain.ScreenReturn {
		r.ReturnPcust = out.ReturnPCust
		return r, nil
	}
	sh, err := h.shown(out, sealed)
	if err != nil {
		return nil, err
	}
	r.Shown = sh
	return r, nil
}

// ---- RPCs ----

// DescribeScreen returns the descriptor the platform derived from the DDS, unchanged.
func (h *Screen) DescribeScreen(ctx context.Context, _ *nw520rv1.Nw520RDescribeScreenRequest) (*nw520rv1.ScreenDescriptor, error) {
	_, span := h.begin(ctx, "DescribeScreen")
	defer span.End()
	return proto.Clone(h.descriptor).(*nw520rv1.ScreenDescriptor), nil
}

// Fmt01 is a key on FMT01. The program only writes FMT01 (it overlays SFLCTL), so a key
// on it is the key the program reads on SFLCTL.
func (h *Screen) Fmt01(ctx context.Context, req *nw520rv1.Nw520RFmt01Request) (*nw520rv1.Nw520RFmt01Response, error) {
	ctx, span := h.begin(ctx, "Fmt01")
	st, start, err := h.openState(req.GetScreenState())
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	var out application.Output
	if start {
		out, err = h.svc.Start(ctx, req.GetPcust())
	} else {
		out, err = h.svc.PressSflctl(ctx, st, req.GetPcust(), keyOf(req.GetKey()), nil)
	}
	if err != nil {
		if e, ok := h.refused(st, err); ok {
			return nil, finish(span, e)
		}
		return nil, finish(span, svcruntime.StatusError(err))
	}
	sealed, err := h.seal(out.State)
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	resp, err := h.fmt01Response(out, sealed)
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	return resp, finish(span, nil)
}

// Sflctl is a key on the subfile control format.
func (h *Screen) Sflctl(ctx context.Context, req *nw520rv1.Nw520RSflctlRequest) (*nw520rv1.Nw520RSflctlResponse, error) {
	ctx, span := h.begin(ctx, "Sflctl")
	st, start, err := h.openState(req.GetScreenState())
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	var out application.Output
	if start {
		out, err = h.svc.Start(ctx, req.GetPcust())
	} else {
		out, err = h.svc.PressSflctl(ctx, st, req.GetPcust(), keyOf(req.GetKey()), nil)
	}
	if err != nil {
		if e, ok := h.refused(st, err); ok {
			return nil, finish(span, e)
		}
		return nil, finish(span, svcruntime.StatusError(err))
	}
	sealed, err := h.seal(out.State)
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	resp, err := h.sflctlResponse(out, sealed)
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	return resp, finish(span, nil)
}

// Sflrec shows a page of the subfile (a page token and no changed rows) or runs the key
// pressed with the changed rows of a page.
func (h *Screen) Sflrec(ctx context.Context, req *nw520rv1.Nw520RSflrecRequest) (*nw520rv1.Nw520RSflrecResponse, error) {
	ctx, span := h.begin(ctx, "Sflrec")
	st, start, err := h.openState(req.GetScreenState())
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	key := keyOf(req.GetKey())
	if !start && len(req.GetRows()) == 0 && key == domain.KeyEnter {
		resp, err := h.page(ctx, st, req)
		if err != nil {
			return nil, finish(span, svcruntime.StatusError(err))
		}
		return resp, finish(span, nil)
	}
	var out application.Output
	if start {
		out, err = h.svc.Start(ctx, req.GetPcust())
	} else {
		rows := make([]domain.SubfileRow, 0, len(req.GetRows()))
		for _, r := range req.GetRows() {
			rows = append(rows, domain.SubfileRow{Opt: r.GetS1Opt(), Code: r.GetS1Code(), Desc: r.GetS1Desc()})
		}
		out, err = h.svc.PressSflctl(ctx, st, req.GetPcust(), key, rows)
	}
	if err != nil {
		if e, ok := h.refused(st, err); ok {
			return nil, finish(span, e)
		}
		return nil, finish(span, svcruntime.StatusError(err))
	}
	sealed, err := h.seal(out.State)
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	resp, err := h.sflrecResponse(out, sealed)
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	return resp, finish(span, nil)
}

// page answers a page request: the screen state is returned as it came.
func (h *Screen) page(ctx context.Context, st application.State, req *nw520rv1.Nw520RSflrecRequest) (*nw520rv1.Nw520RSflrecResponse, error) {
	tok := application.PageToken{Kind: application.KindPage, PCust: st.PCust, Seed: st.Desc0}
	if req.GetPageToken() != "" {
		var err error
		if tok, err = h.openToken(req.GetPageToken()); err != nil {
			return nil, err
		}
	}
	if tok.PCust != st.PCust {
		return nil, domain.ErrStateMismatch()
	}
	if err := h.svc.CheckState(st, req.GetPcust()); err != nil {
		return nil, err
	}
	p, err := h.svc.Page(ctx, req.GetPcust(), tok.Seed, tok.Offset)
	if err != nil {
		return nil, err
	}
	resp := &nw520rv1.Nw520RSflrecResponse{Status: statusOK, Message: p.Message, PageSize: domain.PageSize,
		EndOfList: p.End, Next: domain.ScreenSflctl, ScreenState: req.GetScreenState()}
	for _, r := range p.Rows {
		resp.Rows = append(resp.Rows, &nw520rv1.Nw520RSflrecRow{S1Opt: r.Opt, S1Code: r.Code, S1Desc: r.Desc})
	}
	if !p.End {
		next := tok
		next.Offset = p.NextOffset
		if resp.NextPageToken, err = h.sealToken(next); err != nil {
			return nil, err
		}
	}
	return resp, nil
}

// Addrec is a key on the add format.
func (h *Screen) Addrec(ctx context.Context, req *nw520rv1.Nw520RAddrecRequest) (*nw520rv1.Nw520RAddrecResponse, error) {
	ctx, span := h.begin(ctx, "Addrec")
	st, start, err := h.openState(req.GetScreenState())
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	var out application.Output
	if start {
		out, err = h.svc.Start(ctx, req.GetPcust())
	} else {
		out, err = h.svc.PressAddrec(ctx, st, req.GetPcust(), keyOf(req.GetKey()), req.GetA1Code())
	}
	if err != nil {
		if e, ok := h.refused(st, err); ok {
			return nil, finish(span, e)
		}
		return nil, finish(span, svcruntime.StatusError(err))
	}
	sealed, err := h.seal(out.State)
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	resp, err := h.addrecResponse(out, sealed)
	if err != nil {
		return nil, finish(span, svcruntime.StatusError(err))
	}
	return resp, finish(span, nil)
}
