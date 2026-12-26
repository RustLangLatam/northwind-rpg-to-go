// Package grpchandlers maps the NW190R wire messages to the application and back.
package grpchandlers

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"google.golang.org/protobuf/encoding/protojson"

	"milton_prism/core/services/nw190r/application"
	"milton_prism/core/services/nw190r/domain"
	"milton_prism/core/services/nw190r/screens"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	nw190rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw190r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

const (
	statusOK  = "OK"
	pageKind  = "nw190r.w1sfl.page"
	nextW1ctl = domain.FormatCtl
)

// pageToken is the sealed reference to a page of W1SFL.
type pageToken struct {
	Kind   string `json:"k"`
	Pos    string `json:"p"`
	Offset int    `json:"o"`
}

// Handler serves the program rpc and the screen rpcs of NW190R.
type Handler struct {
	nw190rv1.UnimplementedNw190RServiceServer
	svc *application.Service
	cfg screenstate.Config
}

// Screen serves Nw190rScreen with the same state configuration.
type Screen struct {
	nw190rv1.UnimplementedNw190RScreenServer
	h *Handler
}

// New builds the handler.
func New(svc *application.Service, cfg screenstate.Config) *Handler {
	return &Handler{svc: svc, cfg: cfg}
}

// ScreenServer returns the Nw190rScreen implementation sharing h's service.
func (h *Handler) ScreenServer() *Screen { return &Screen{h: h} }

// Nw190r runs the program with its *ENTRY parameter.
func (h *Handler) Nw190R(ctx context.Context, req *nw190rv1.Nw190RRequest) (*nw190rv1.Nw190RResponse, error) {
	ctx, sp := otel.Tracer("nw190r").Start(ctx, "Nw190r")
	defer sp.End()
	pkey, err := h.svc.Run(ctx, req.GetPkey())
	if err != nil {
		sp.SetStatus(codes.Error, "run failed")
		return nil, svcruntime.StatusError(err)
	}
	return &nw190rv1.Nw190RResponse{Status: statusOK, Pkey: pkey}, nil
}

// DescribeScreen returns the embedded descriptor unchanged.
func (s *Screen) DescribeScreen(context.Context, *nw190rv1.Nw190RDescribeScreenRequest) (*nw190rv1.ScreenDescriptor, error) {
	var d nw190rv1.ScreenDescriptor
	if err := protojson.Unmarshal(screens.Descriptor, &d); err != nil {
		return nil, svcruntime.StatusError(domainerr.Wrap(domainerr.Internal, "descriptor unreadable", err))
	}
	return &d, nil
}

func domainKey(k nw190rv1.Nw190RKey) domain.Key {
	if k == nw190rv1.Nw190RKey_NW190R_KEY_CF12 {
		return domain.KeyCF12
	}
	return domain.KeyEnter
}

// openState opens a sealed state; empty reports the program starting.
func (h *Handler) openState(sealed string) (st application.State, empty bool, err error) {
	st, err = screenstate.Open[application.State](h.cfg, sealed)
	switch {
	case err == nil:
		return st, false, nil
	case errors.Is(err, screenstate.ErrEmpty):
		return application.State{}, true, nil
	}
	return application.State{}, false, domain.Invalid("screen_state is not valid: send back the screen_state of the last response")
}

func (h *Handler) seal(st application.State) (string, error) {
	s, err := screenstate.Seal(h.cfg, st)
	if err != nil {
		return "", domainerr.Wrap(domainerr.Internal, "screen state cannot be sealed", err)
	}
	return s, nil
}

func (h *Handler) sealPage(ref application.PageRef) (string, error) {
	s, err := screenstate.Seal(h.cfg, pageToken{Kind: pageKind, Pos: ref.Pos, Offset: ref.Offset})
	if err != nil {
		return "", domainerr.Wrap(domainerr.Internal, "page token cannot be sealed", err)
	}
	return s, nil
}

func (h *Handler) openPage(tok string, st application.State) (application.PageRef, error) {
	if tok == "" {
		return application.PageRef{Pos: st.Svpos}, nil
	}
	t, err := screenstate.Open[pageToken](h.cfg, tok)
	if err != nil || t.Kind != pageKind || t.Offset < 0 || t.Offset > domain.SflSize {
		return application.PageRef{}, domain.Invalid(fmt.Sprintf("page_token is not valid: send a token of the control response or next_page_token (offset 0 to %d)", domain.SflSize))
	}
	return application.PageRef{Pos: t.Pos, Offset: t.Offset}, nil
}

// refused answers a display station refusal with the state holding its input.
func (h *Handler) refused(err error, st application.State) (error, bool) {
	var r *screenstate.Refusal
	if !errors.As(err, &r) {
		return nil, false
	}
	st.Device = r.Device
	sealed, serr := h.seal(st)
	if serr != nil {
		return svcruntime.StatusError(serr), true
	}
	return screengrpc.Refused(r, sealed), true
}

func (h *Handler) controlResponse(scr application.Screen, st application.State) (*nw190rv1.Nw190RW1CtlResponse, error) {
	tok, err := h.sealPage(scr.First)
	if err != nil {
		return nil, err
	}
	sealed, err := h.seal(st)
	if err != nil {
		return nil, err
	}
	return &nw190rv1.Nw190RW1CtlResponse{
		Status: statusOK, Next: nextW1ctl, W1Pos: scr.Pos, PageToken: tok,
		Ind_31: scr.SubfileDisplay, Ind_32: scr.ControlDisplay, Ind_33: scr.SubfileClear, Ind_34: scr.SubfileEnd,
		ScreenState: sealed,
	}, nil
}

// W1ctl is a key on the control format.
func (s *Screen) W1Ctl(ctx context.Context, req *nw190rv1.Nw190RW1CtlRequest) (*nw190rv1.Nw190RW1CtlResponse, error) {
	h := s.h
	ctx, sp := otel.Tracer("nw190r").Start(ctx, "W1ctl")
	defer sp.End()
	resp, err := h.w1ctl(ctx, req)
	if err != nil {
		sp.SetStatus(codes.Error, "W1ctl failed")
		return nil, svcruntime.StatusError(err)
	}
	return resp, nil
}

func (h *Handler) w1ctl(ctx context.Context, req *nw190rv1.Nw190RW1CtlRequest) (*nw190rv1.Nw190RW1CtlResponse, error) {
	st, empty, err := h.openState(req.GetScreenState())
	if err != nil {
		return nil, err
	}
	if empty { // the program starting: LOAD and the first EXFMT; nothing of the request is read
		st, scr, err := h.svc.Start(ctx)
		if err != nil {
			return nil, err
		}
		return h.controlResponse(scr, st)
	}
	next, res, err := h.svc.PressControl(ctx, st, domainKey(req.GetKey()), req.GetW1Pos(), req.GetPkey())
	if err != nil {
		if rerr, ok := h.refused(err, st); ok {
			return nil, rerr
		}
		return nil, err
	}
	if res.Return {
		return &nw190rv1.Nw190RW1CtlResponse{Status: statusOK, Next: domain.NextReturn, ReturnPkey: res.Pkey}, nil
	}
	return h.controlResponse(res.Screen, next)
}

func toWire(rows []domain.SflRow) []*nw190rv1.Nw190RW1SflRow {
	out := make([]*nw190rv1.Nw190RW1SflRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, &nw190rv1.Nw190RW1SflRow{W1Opt: r.Opt, W1Key: r.Key, W1Name: r.Name})
	}
	return out
}

func fromWire(rows []*nw190rv1.Nw190RW1SflRow) ([]domain.SflRow, error) {
	out := make([]domain.SflRow, 0, len(rows))
	for i, r := range rows {
		switch {
		case len(r.GetW1Opt()) > domain.OptLen:
			return nil, domain.Invalid(fmt.Sprintf("rows[%d].w1opt must be at most %d character", i, domain.OptLen))
		case len(r.GetW1Key()) > domain.KeyLen:
			return nil, domain.Invalid(fmt.Sprintf("rows[%d].w1key must be at most %d characters", i, domain.KeyLen))
		case len(r.GetW1Name()) > domain.NameLen:
			return nil, domain.Invalid(fmt.Sprintf("rows[%d].w1name must be at most %d characters", i, domain.NameLen))
		}
		out = append(out, domain.SflRow{Opt: r.GetW1Opt(), Key: r.GetW1Key(), Name: r.GetW1Name()})
	}
	return out, nil
}

// W1sfl is a page request or a key pressed with changed rows of the subfile.
func (s *Screen) W1Sfl(ctx context.Context, req *nw190rv1.Nw190RW1SflRequest) (*nw190rv1.Nw190RW1SflResponse, error) {
	ctx, sp := otel.Tracer("nw190r").Start(ctx, "W1sfl")
	defer sp.End()
	resp, err := s.h.w1sfl(ctx, req)
	if err != nil {
		sp.SetStatus(codes.Error, "W1sfl failed")
		return nil, svcruntime.StatusError(err)
	}
	return resp, nil
}

func (h *Handler) pageResponse(p application.Page) (*nw190rv1.Nw190RW1SflResponse, error) {
	resp := &nw190rv1.Nw190RW1SflResponse{
		Status: statusOK, Message: p.Message, Rows: toWire(p.Rows),
		PageSize: domain.PageSize, EndOfList: p.End, Next: nextW1ctl,
	}
	if p.Next != nil {
		tok, err := h.sealPage(*p.Next)
		if err != nil {
			return nil, err
		}
		resp.NextPageToken = tok
	}
	return resp, nil
}

func (h *Handler) w1sfl(ctx context.Context, req *nw190rv1.Nw190RW1SflRequest) (*nw190rv1.Nw190RW1SflResponse, error) {
	st, empty, err := h.openState(req.GetScreenState())
	if err != nil {
		return nil, err
	}
	if empty { // the program starting: the first screen and its first page
		st, scr, err := h.svc.Start(ctx)
		if err != nil {
			return nil, err
		}
		page, err := h.svc.ReadPage(ctx, scr.First)
		if err != nil {
			return nil, err
		}
		return h.withShown(page, scr, st)
	}
	ref, err := h.openPage(req.GetPageToken(), st)
	if err != nil {
		return nil, err
	}
	rows, err := fromWire(req.GetRows())
	if err != nil {
		return nil, err
	}
	next, res, err := h.svc.PressSubfile(ctx, st, ref, domainKey(req.GetKey()), rows, req.GetPkey())
	if err != nil {
		if rerr, ok := h.refused(err, st); ok {
			return nil, rerr
		}
		return nil, err
	}
	if res.Return {
		resp, err := h.pageResponse(application.Page{Message: res.Page.Message})
		if err != nil {
			return nil, err
		}
		resp.Next, resp.ReturnPkey = domain.NextReturn, res.Pkey
		return resp, nil
	}
	if res.Continue != nil {
		return h.withShown(res.Page, *res.Continue, next)
	}
	resp, err := h.pageResponse(res.Page)
	if err != nil {
		return nil, err
	}
	if resp.ScreenState, err = h.seal(next); err != nil {
		return nil, err
	}
	return resp, nil
}

func (h *Handler) withShown(page application.Page, scr application.Screen, st application.State) (*nw190rv1.Nw190RW1SflResponse, error) {
	resp, err := h.pageResponse(page)
	if err != nil {
		return nil, err
	}
	ctl, err := h.controlResponse(scr, st)
	if err != nil {
		return nil, err
	}
	resp.ScreenState = ctl.GetScreenState()
	resp.Shown = &nw190rv1.Nw190RShown{W1Ctl: ctl}
	return resp, nil
}
