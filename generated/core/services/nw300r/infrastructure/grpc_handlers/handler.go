// Package grpchandlers exposes program NW300R and its screens over gRPC. It only maps
// wire messages to the application's types and back, seals the screen state and
// answers errors through svcruntime.StatusError.
package grpchandlers

import (
	"context"
	"errors"
	"fmt"
	"unicode/utf8"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"google.golang.org/protobuf/encoding/protojson"

	"milton_prism/core/services/nw300r/application"
	"milton_prism/core/services/nw300r/domain"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw300r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

const statusOK = "OK"

// Handler implements Nw300rService and Nw300rScreen.
type Handler struct {
	pb.UnimplementedNw300RServiceServer
	pb.UnimplementedNw300RScreenServer
	svc        *application.Service
	cfg        screenstate.Config
	descriptor *pb.ScreenDescriptor
}

// NewHandler builds the handler; descriptor is the embedded protojson of the screens.
func NewHandler(svc *application.Service, cfg screenstate.Config, descriptor []byte) (*Handler, error) {
	d := &pb.ScreenDescriptor{}
	if err := protojson.Unmarshal(descriptor, d); err != nil {
		return nil, fmt.Errorf("nw300r: screen descriptor: %w", err)
	}
	return &Handler{svc: svc, cfg: cfg, descriptor: d}, nil
}

var tracer = otel.Tracer("nw300r")

// Nw300R is the program's own rpc: the program is interactive and runs through the
// screen service, so the call reports that the file is reachable.
func (h *Handler) Nw300R(ctx context.Context, _ *pb.Nw300RRequest) (*pb.Nw300RResponse, error) {
	ctx, sp := tracer.Start(ctx, "Nw300rService/Nw300r")
	defer sp.End()
	if err := h.svc.Health(ctx); err != nil {
		sp.SetStatus(codes.Error, "failed")
		return nil, svcruntime.StatusError(err)
	}
	return &pb.Nw300RResponse{Status: statusOK}, nil
}

// DescribeScreen returns the descriptor unchanged.
func (h *Handler) DescribeScreen(context.Context, *pb.Nw300RDescribeScreenRequest) (*pb.ScreenDescriptor, error) {
	return h.descriptor, nil
}

func keyOf(k pb.Nw300RKey) (application.Key, error) {
	switch k {
	case pb.Nw300RKey_NW300R_KEY_ENTER:
		return application.KeyEnter, nil
	case pb.Nw300RKey_NW300R_KEY_CF03:
		return application.KeyCF03, nil
	case pb.Nw300RKey_NW300R_KEY_CF12:
		return application.KeyCF12, nil
	case pb.Nw300RKey_NW300R_KEY_CF06:
		return application.KeyCF06, nil
	}
	return "", domain.Invalid(domain.CodeKeyNotAvailable, "the key is not one of Enter, CF03, CF06, CF12")
}

func tooLong(field string, v string, max int) error {
	if utf8.RuneCountInString(v) > max {
		return domain.Invalid(domain.CodeFieldTooLong, fmt.Sprintf("%s is longer than %d characters", field, max))
	}
	return nil
}

func checkAll(errs ...error) error { return errors.Join(errs...) }

// run opens the state, runs fn (or the program start when there is none), seals the
// new state and returns the outcome. A display-station refusal is answered here.
func (h *Handler) run(ctx context.Context, name, sealedState string, fn func(context.Context, application.State) (application.Outcome, error)) (application.Outcome, string, error) {
	ctx, sp := tracer.Start(ctx, "Nw300rScreen/"+name)
	defer sp.End()
	st, err := screenstate.Open[application.State](h.cfg, sealedState)
	var out application.Outcome
	switch {
	case errors.Is(err, screenstate.ErrEmpty):
		out, err = h.svc.Start(ctx) // the program starts: the request is not looked at
	case err != nil:
		sp.SetStatus(codes.Error, "state")
		return out, "", svcruntime.StatusError(domain.Invalid(domain.CodeBadState, "the screen_state or page_token is not valid"))
	default:
		out, err = fn(ctx, st)
	}
	if err != nil {
		sp.SetStatus(codes.Error, "failed")
		var ref *screenstate.Refusal
		if errors.As(err, &ref) {
			st.Device = ref.Device
			sealed, serr := screenstate.Seal(h.cfg, st)
			if serr != nil {
				return out, "", svcruntime.StatusError(serr)
			}
			return out, "", screengrpc.Refused(ref, sealed)
		}
		return out, "", svcruntime.StatusError(err)
	}
	if out.Next == application.ScreenReturn {
		return out, "", nil // LR: the program ended, there is no state to keep
	}
	sealed, err := screenstate.Seal(h.cfg, out.State)
	if err != nil {
		return out, "", svcruntime.StatusError(err)
	}
	return out, sealed, nil
}

func (h *Handler) token(pos string, offset int) (string, error) {
	return screenstate.Seal(h.cfg, application.PageToken{Pos: pos, Offset: offset})
}

func sflctlResponse(h *Handler, out application.Outcome, sealed string) (*pb.Nw300RSflctlResponse, error) {
	r := &pb.Nw300RSflctlResponse{Status: statusOK, Next: out.Next, ScreenState: sealed}
	if out.Next != application.ScreenSflctl || out.Sfl == nil {
		return r, nil
	}
	tok, err := h.token(out.Sfl.Pos, 0)
	if err != nil {
		return nil, err
	}
	r.Message, r.C1Pos, r.PageToken = out.Message, out.Sfl.C1pos, tok
	r.Ind_31, r.Ind_32, r.Ind_33, r.Ind_34 = out.Sfl.Ind31, out.Sfl.Ind32, out.Sfl.Ind33, out.Sfl.Ind34
	return r, nil
}

func dtlrecResponse(out application.Outcome, sealed string) (*pb.Nw300RDtlrecResponse, error) {
	r := &pb.Nw300RDtlrecResponse{Status: statusOK, Next: out.Next, ScreenState: sealed}
	if out.Next != application.ScreenDtlrec || out.Dtl == nil {
		return r, nil
	}
	d := out.Dtl
	sup, err := domain.SupInt(d.Rec.Sup)
	if err != nil {
		return nil, err
	}
	r.Message, r.D1Mode, r.Smsup = out.Message, d.Mode, sup
	r.Smname, r.Smcont, r.Smtitl, r.Smaddr = d.Rec.Name, d.Rec.Cont, d.Rec.Titl, d.Rec.Addr
	r.Smcity, r.Smregn, r.Smpost, r.Smcnty = d.Rec.City, d.Rec.Regn, d.Rec.Post, d.Rec.Cnty
	r.Smphon, r.Smfax, r.Smhome = d.Rec.Phon, d.Rec.Fax, d.Rec.Home
	r.Ind_40, r.Ind_41, r.Ind_51, r.Ind_53, r.Ind_54, r.Ind_57 = d.Ind40, d.Ind41, d.Ind51, d.Ind53, d.Ind54, d.Ind57
	return r, nil
}

func dltrecResponse(out application.Outcome, sealed string) (*pb.Nw300RDltrecResponse, error) {
	r := &pb.Nw300RDltrecResponse{Status: statusOK, Next: out.Next, ScreenState: sealed}
	if out.Next != application.ScreenDltrec || out.Dlt == nil {
		return r, nil
	}
	sup, err := domain.SupFromText(out.Dlt.Sup)
	if err != nil {
		return nil, err
	}
	n, err := domain.SupInt(sup)
	if err != nil {
		return nil, err
	}
	r.Message, r.D2Sup, r.D2Name, r.D2Conf = out.Message, n, out.Dlt.Name, out.Dlt.Conf
	return r, nil
}

// shownOf is the next screen as that format's own response, when it is another format.
func (h *Handler) shownOf(out application.Outcome, sealed, own string) (*pb.Nw300RShown, error) {
	if out.Next == own || out.Next == application.ScreenReturn {
		return nil, nil
	}
	s := &pb.Nw300RShown{}
	var err error
	switch out.Next {
	case application.ScreenSflctl:
		s.Sflctl, err = sflctlResponse(h, out, sealed)
	case application.ScreenDtlrec:
		s.Dtlrec, err = dtlrecResponse(out, sealed)
	case application.ScreenDltrec:
		s.Dltrec, err = dltrecResponse(out, sealed)
	default:
		err = fmt.Errorf("nw300r: unknown next screen %q", out.Next)
	}
	return s, err
}

// Fmt01 has no read in the program (it is only written, before SFLCTL): a call starts the
// program, and any later call is refused.
func (h *Handler) Fmt01(ctx context.Context, req *pb.Nw300RFmt01Request) (*pb.Nw300RFmt01Response, error) {
	out, sealed, err := h.run(ctx, "Fmt01", req.GetScreenState(), func(context.Context, application.State) (application.Outcome, error) {
		return application.Outcome{}, domain.Precondition(domain.CodeWrongScreen, "FMT01 is write-only: send the key to the screen the program shows")
	})
	if err != nil {
		return nil, err
	}
	shown, err := h.shownOf(out, sealed, application.ScreenFmt01)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return &pb.Nw300RFmt01Response{Status: statusOK, Message: out.Message, Next: out.Next, Msglin: out.Message, ScreenState: sealed, Shown: shown}, nil
}

// Sflctl is a key pressed on the subfile control.
func (h *Handler) Sflctl(ctx context.Context, req *pb.Nw300RSflctlRequest) (*pb.Nw300RSflctlResponse, error) {
	out, sealed, err := h.run(ctx, "Sflctl", req.GetScreenState(), func(ctx context.Context, st application.State) (application.Outcome, error) {
		key, err := keyOf(req.GetKey())
		if err != nil {
			return application.Outcome{}, err
		}
		if err := tooLong("c1pos", req.GetC1Pos(), domain.LenPos); err != nil {
			return application.Outcome{}, err
		}
		return h.svc.Sflctl(ctx, st, key, req.GetC1Pos())
	})
	if err != nil {
		return nil, err
	}
	r, err := sflctlResponse(h, out, sealed)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	if r.Shown, err = h.shownOf(out, sealed, application.ScreenSflctl); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return r, nil
}

func rowsOf(p *application.Page) ([]*pb.Nw300RSflrecRow, error) {
	rows := make([]*pb.Nw300RSflrecRow, 0, len(p.Rows))
	for _, e := range p.Rows {
		sup, err := domain.SupInt(e.Sup)
		if err != nil {
			return nil, err
		}
		rows = append(rows, &pb.Nw300RSflrecRow{S1Sup: sup, S1Name: e.Name, S1City: e.City, S1Cnty: e.Cnty})
	}
	return rows, nil
}

// Sflrec shows a page of the subfile or acts on the rows the user changed on it.
func (h *Handler) Sflrec(ctx context.Context, req *pb.Nw300RSflrecRequest) (*pb.Nw300RSflrecResponse, error) {
	var tok application.PageToken
	if req.GetPageToken() != "" {
		t, err := screenstate.Open[application.PageToken](h.cfg, req.GetPageToken())
		if err != nil {
			return nil, svcruntime.StatusError(domain.Invalid(domain.CodeBadState, "the screen_state or page_token is not valid"))
		}
		tok = t
	}
	out, sealed, err := h.run(ctx, "Sflrec", req.GetScreenState(), func(ctx context.Context, st application.State) (application.Outcome, error) {
		key, err := keyOf(req.GetKey())
		if err != nil {
			return application.Outcome{}, err
		}
		opts := make([]string, 0, len(req.GetRows()))
		for _, r := range req.GetRows() {
			if err := tooLong("s1opt", r.GetS1Opt(), domain.LenOpt); err != nil {
				return application.Outcome{}, err
			}
			opts = append(opts, r.GetS1Opt())
		}
		if req.GetPageToken() == "" { // no token: the first page of the position the screen was loaded with
			tok = application.PageToken{Pos: st.SvPos}
		}
		return h.svc.Sflrec(ctx, st, key, tok, opts)
	})
	if err != nil {
		return nil, err
	}
	r := &pb.Nw300RSflrecResponse{Status: statusOK, Message: out.Message, PageSize: domain.SflPage, Next: out.Next, ScreenState: sealed}
	if out.Page != nil {
		if r.Rows, err = rowsOf(out.Page); err != nil {
			return nil, svcruntime.StatusError(err)
		}
		r.EndOfList = out.Page.End
		if !out.Page.End {
			if r.NextPageToken, err = h.token(h.posOf(out, tok), out.Page.NextOffset); err != nil {
				return nil, svcruntime.StatusError(err)
			}
		}
	}
	switch {
	case out.Next == application.ScreenSflctl && out.Sfl != nil:
		// the control was written again (a reload): its own response, with the FMT01 message, goes in shown
		if r.Shown, err = h.shownOf(application.Outcome{State: out.State, Next: out.Next, Message: out.Message, Sfl: out.Sfl}, sealed, ""); err != nil {
			return nil, svcruntime.StatusError(err)
		}
		r.Message = ""
	case out.Next == application.ScreenSflctl:
		// a page request: the page is shown inside the control, nothing else changed
	default:
		if r.Shown, err = h.shownOf(out, sealed, application.ScreenSflrec); err != nil {
			return nil, svcruntime.StatusError(err)
		}
	}
	return r, nil
}

func (h *Handler) posOf(out application.Outcome, tok application.PageToken) string {
	if out.Sfl != nil {
		return out.Sfl.Pos
	}
	return tok.Pos
}

// Dtlrec is a key pressed on the supplier detail screen.
func (h *Handler) Dtlrec(ctx context.Context, req *pb.Nw300RDtlrecRequest) (*pb.Nw300RDtlrecResponse, error) {
	out, sealed, err := h.run(ctx, "Dtlrec", req.GetScreenState(), func(ctx context.Context, st application.State) (application.Outcome, error) {
		key, err := keyOf(req.GetKey())
		if err != nil {
			return application.Outcome{}, err
		}
		if req.GetSmsup() < 0 || req.GetSmsup() > domain.MaxSupplier {
			return application.Outcome{}, domain.Invalid(domain.CodeSupplierRange, "smsup must be between 0 and 99999")
		}
		if err := checkAll(
			tooLong("smname", req.GetSmname(), domain.LenName), tooLong("smcont", req.GetSmcont(), domain.LenCont),
			tooLong("smtitl", req.GetSmtitl(), domain.LenTitl), tooLong("smaddr", req.GetSmaddr(), domain.LenAddr),
			tooLong("smcity", req.GetSmcity(), domain.LenCity), tooLong("smregn", req.GetSmregn(), domain.LenRegn),
			tooLong("smpost", req.GetSmpost(), domain.LenPost), tooLong("smcnty", req.GetSmcnty(), domain.LenCnty),
			tooLong("smphon", req.GetSmphon(), domain.LenPhon), tooLong("smfax", req.GetSmfax(), domain.LenFax),
			tooLong("smhome", req.GetSmhome(), domain.LenHome)); err != nil {
			return application.Outcome{}, err
		}
		return h.svc.Dtlrec(ctx, st, key, application.DtlInput{
			Name: req.GetSmname(), Cont: req.GetSmcont(), Titl: req.GetSmtitl(), Addr: req.GetSmaddr(),
			City: req.GetSmcity(), Regn: req.GetSmregn(), Post: req.GetSmpost(), Cnty: req.GetSmcnty(),
			Phon: req.GetSmphon(), Fax: req.GetSmfax(), Home: req.GetSmhome()})
	})
	if err != nil {
		return nil, err
	}
	r, err := dtlrecResponse(out, sealed)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	if r.Shown, err = h.shownOf(out, sealed, application.ScreenDtlrec); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return r, nil
}

// Dltrec is a key pressed on the delete confirmation screen.
func (h *Handler) Dltrec(ctx context.Context, req *pb.Nw300RDltrecRequest) (*pb.Nw300RDltrecResponse, error) {
	out, sealed, err := h.run(ctx, "Dltrec", req.GetScreenState(), func(ctx context.Context, st application.State) (application.Outcome, error) {
		key, err := keyOf(req.GetKey())
		if err != nil {
			return application.Outcome{}, err
		}
		if err := tooLong("d2conf", req.GetD2Conf(), domain.LenConf); err != nil {
			return application.Outcome{}, err
		}
		return h.svc.Dltrec(ctx, st, key, req.GetD2Conf())
	})
	if err != nil {
		return nil, err
	}
	r, err := dltrecResponse(out, sealed)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	if r.Shown, err = h.shownOf(out, sealed, application.ScreenDltrec); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return r, nil
}
