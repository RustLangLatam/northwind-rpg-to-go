// Package grpchandlers maps the Nw100rScreen and Nw100rService wire messages to the
// application and back. It holds no business rule.
package grpchandlers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"milton_prism/core/services/nw100r/application"
	"milton_prism/core/services/nw100r/domain"
	"milton_prism/core/shared/svcruntime"
	applog "milton_prism/pkg/log"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw100r/v1"
	"milton_prism/pkg/screenstate/screengrpc"
)

const statusOK = "OK"

var tracer = otel.Tracer("nw100r/grpc_handlers")

// NewCallCounter is the counter of screen calls by rpc and gRPC code; register it on
// the runtime's registry.
func NewCallCounter() *prometheus.CounterVec {
	return prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nw100r_screen_calls_total",
		Help: "Screen calls of NW100R by rpc and gRPC status code.",
	}, []string{"rpc", "code"})
}

// ScreenHandler serves Nw100rScreen.
type ScreenHandler struct {
	pb.UnimplementedNw100RScreenServer
	svc        *application.Service
	descriptor *pb.ScreenDescriptor
	calls      *prometheus.CounterVec
}

// NewScreenHandler builds the handler; descriptor is the embedded protojson of the
// ScreenDescriptor, served unchanged.
func NewScreenHandler(svc *application.Service, descriptor []byte, calls *prometheus.CounterVec) (*ScreenHandler, error) {
	d := &pb.ScreenDescriptor{}
	if err := protojson.Unmarshal(descriptor, d); err != nil {
		return nil, err
	}
	return &ScreenHandler{svc: svc, descriptor: d, calls: calls}, nil
}

// requestID is x-request-id, else the trace parent of the caller, else a new one.
func requestID(ctx context.Context) string {
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		for _, k := range []string{"x-request-id", "traceparent"} {
			if v := md.Get(k); len(v) > 0 && v[0] != "" {
				return v[0]
			}
		}
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(b[:])
}

// enter opens the span of a call and sets the request context of the logger.
func (h *ScreenHandler) enter(ctx context.Context, rpc string) (context.Context, func(error)) {
	ctx, span := tracer.Start(ctx, "Nw100rScreen/"+rpc)
	traceID := ""
	if sc := span.SpanContext(); sc.IsValid() {
		traceID = sc.TraceID().String()
	}
	applog.SetRequestContext(requestID(ctx), traceID)
	return ctx, func(err error) {
		code := grpccodes.OK
		if err != nil {
			code = status.Code(err)
			span.SetStatus(codes.Error, code.String())
		}
		h.calls.WithLabelValues(rpc, code.String()).Inc()
		span.End()
		applog.ClearRequestContext()
	}
}

// fail maps an application error to the status the caller sees; a display-station
// refusal carries the sealed state.
func fail(err error) error {
	var re *application.RefusedError
	if errors.As(err, &re) {
		return screengrpc.Refused(re.Refusal, re.Sealed)
	}
	return svcruntime.StatusError(err)
}

func keyOf(k pb.Nw100RKey) (application.Key, error) {
	switch k {
	case pb.Nw100RKey_NW100R_KEY_ENTER:
		return application.KeyEnter, nil
	case pb.Nw100RKey_NW100R_KEY_CF03:
		return application.KeyCF03, nil
	case pb.Nw100RKey_NW100R_KEY_CF12:
		return application.KeyCF12, nil
	case pb.Nw100RKey_NW100R_KEY_CF06:
		return application.KeyCF06, nil
	}
	return "", domain.ErrUnknownKey()
}

// DescribeScreen returns the platform's descriptor as embedded.
func (h *ScreenHandler) DescribeScreen(_ context.Context, _ *pb.Nw100RDescribeScreenRequest) (*pb.ScreenDescriptor, error) {
	d, ok := proto.Clone(h.descriptor).(*pb.ScreenDescriptor)
	if !ok {
		return nil, svcruntime.StatusError(errors.New("nw100r: descriptor clone"))
	}
	return d, nil
}

// ---- output mapping -----------------------------------------------------------

func callOf(c *application.Call) *pb.Nw100RCall {
	if c == nil {
		return nil
	}
	if c.Program == application.ProgramNW610R {
		return &pb.Nw100RCall{Nw610R: &pb.Nw100RCallNw610R{Lda: c.Lda}}
	}
	return &pb.Nw100RCall{Nw520R: &pb.Nw100RCallNw520R{Pcust: c.Pcust}}
}

func fmt01Of(o *application.Output) *pb.Nw100RFmt01Response {
	return &pb.Nw100RFmt01Response{Status: statusOK, Message: o.Message, Next: o.Next, Msglin: o.Msglin,
		ReturnLda: o.Lda, ScreenState: o.State, Call: callOf(o.Call)}
}

func sflctlOf(o *application.Output) *pb.Nw100RSflctlResponse {
	r := &pb.Nw100RSflctlResponse{Status: statusOK, Message: o.Message, Next: o.Next, ReturnLda: o.Lda,
		ScreenState: o.State, Call: callOf(o.Call)}
	if s := o.Sflctl; s != nil {
		r.C1Pos, r.PageToken = s.C1Pos, s.PageToken
		r.Ind_31, r.Ind_32, r.Ind_33, r.Ind_34 = s.Ind31, s.Ind32, s.Ind33, s.Ind34
	}
	return r
}

func dtlrecOf(o *application.Output) *pb.Nw100RDtlrecResponse {
	r := &pb.Nw100RDtlrecResponse{Status: statusOK, Message: o.Message, Next: o.Next, ReturnLda: o.Lda,
		ScreenState: o.State, Call: callOf(o.Call)}
	if s := o.Dtlrec; s != nil {
		r.D1Mode, r.D1Cust, r.D1Name, r.D1Cont, r.D1Titl, r.D1Addr = s.Mode, s.Cust, s.Name, s.Cont, s.Titl, s.Addr
		r.D1City, r.D1Regn, r.D1Post, r.D1Cnty, r.D1Phon, r.D1Fax = s.City, s.Regn, s.Post, s.Cnty, s.Phon, s.Fax
		r.D1Crdt, r.D1Chdt, r.D1Chus = s.CrDt, s.ChDt, s.ChUs
		r.Ind_40, r.Ind_41, r.Ind_51, r.Ind_53 = s.Ind40, s.Ind41, s.Ind51, s.Ind53
		r.Ind_54, r.Ind_55, r.Ind_56, r.Ind_57 = s.Ind54, s.Ind55, s.Ind56, s.Ind57
	}
	return r
}

func dltrecOf(o *application.Output) *pb.Nw100RDltrecResponse {
	r := &pb.Nw100RDltrecResponse{Status: statusOK, Message: o.Message, Next: o.Next, ReturnLda: o.Lda,
		ScreenState: o.State, Call: callOf(o.Call)}
	if s := o.Dltrec; s != nil {
		r.D2Cust, r.D2Name, r.D2Conf = s.Cust, s.Name, s.Conf
	}
	return r
}

// shownOf is the format the program shows next, when it is not the one of the rpc.
func shownOf(o *application.Output, own string) *pb.Nw100RShown {
	if o.Call != nil || o.Next == own || o.Next == application.NextReturn {
		return nil
	}
	switch o.Next {
	case application.NextSflctl:
		s := sflctlOf(o)
		return &pb.Nw100RShown{Sflctl: s}
	case application.NextDtlrec:
		return &pb.Nw100RShown{Dtlrec: dtlrecOf(o)}
	case application.NextDltrec:
		return &pb.Nw100RShown{Dltrec: dltrecOf(o)}
	}
	return nil
}

// stripped is an output whose own-format fields the rpc does not carry: only its
// envelope (message, next, lda, state), because the screen is in `shown`.
func envelope(o *application.Output) *application.Output {
	return &application.Output{Next: o.Next, Message: o.Message, Lda: o.Lda, State: o.State, Call: o.Call}
}

// ---- the rpcs -----------------------------------------------------------------

// Fmt01 is a key on FMT01.
func (h *ScreenHandler) Fmt01(ctx context.Context, req *pb.Nw100RFmt01Request) (_ *pb.Nw100RFmt01Response, err error) {
	ctx, done := h.enter(ctx, "Fmt01")
	defer func() { done(err) }()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	out, err := h.svc.Fmt01(ctx, application.KeyIn{Key: key, Lda: req.GetLda(), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	r := fmt01Of(envelope(out))
	r.Msglin = out.Msglin
	r.Shown = shownOf(out, "")
	return r, nil
}

// Sflctl is a key on SFLCTL.
func (h *ScreenHandler) Sflctl(ctx context.Context, req *pb.Nw100RSflctlRequest) (_ *pb.Nw100RSflctlResponse, err error) {
	ctx, done := h.enter(ctx, "Sflctl")
	defer func() { done(err) }()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	out, err := h.svc.Sflctl(ctx, application.SflctlIn{Key: key, C1Pos: req.GetC1Pos(), Lda: req.GetLda(), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	if out.Sflctl != nil {
		return sflctlOf(out), nil
	}
	r := sflctlOf(envelope(out))
	r.Shown = shownOf(out, application.NextSflctl)
	return r, nil
}

// Sflrec shows a page of the subfile, or is a key pressed with the changed rows.
func (h *ScreenHandler) Sflrec(ctx context.Context, req *pb.Nw100RSflrecRequest) (_ *pb.Nw100RSflrecResponse, err error) {
	ctx, done := h.enter(ctx, "Sflrec")
	defer func() { done(err) }()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	rows := make([]application.PageRow, 0, len(req.GetRows()))
	for _, r := range req.GetRows() {
		rows = append(rows, application.PageRow{Opt: r.GetS1Opt(), Cust: r.GetS1Cust()})
	}
	page, out, err := h.svc.Sflrec(ctx, application.SflrecIn{Key: key, Rows: rows, PageToken: req.GetPageToken(),
		Lda: req.GetLda(), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	if page != nil {
		r := &pb.Nw100RSflrecResponse{Status: statusOK, PageSize: domain.SflPage, NextPageToken: page.NextPageToken,
			EndOfList: page.EndOfList, Next: application.NextSflctl, ReturnLda: page.Lda, ScreenState: req.GetScreenState()}
		for _, p := range page.Rows {
			r.Rows = append(r.Rows, &pb.Nw100RSflrecRow{S1Opt: p.Opt, S1Cust: p.Cust, S1Name: p.Name, S1City: p.City, S1Cnty: p.Cnty})
		}
		return r, nil
	}
	return &pb.Nw100RSflrecResponse{Status: statusOK, Message: out.Message, Next: out.Next, ReturnLda: out.Lda,
		ScreenState: out.State, PageSize: domain.SflPage, Shown: shownOf(out, ""), Call: callOf(out.Call)}, nil
}

// Dtlrec is a key on DTLREC.
func (h *ScreenHandler) Dtlrec(ctx context.Context, req *pb.Nw100RDtlrecRequest) (_ *pb.Nw100RDtlrecResponse, err error) {
	ctx, done := h.enter(ctx, "Dtlrec")
	defer func() { done(err) }()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	out, err := h.svc.Dtlrec(ctx, application.KeyIn{Key: key, Lda: req.GetLda(), State: req.GetScreenState(), Fields: map[string]string{
		"d1cust": req.GetD1Cust(), "d1name": req.GetD1Name(), "d1cont": req.GetD1Cont(), "d1titl": req.GetD1Titl(),
		"d1addr": req.GetD1Addr(), "d1city": req.GetD1City(), "d1regn": req.GetD1Regn(), "d1post": req.GetD1Post(),
		"d1cnty": req.GetD1Cnty(), "d1phon": req.GetD1Phon(), "d1fax": req.GetD1Fax(),
	}})
	if err != nil {
		return nil, fail(err)
	}
	if out.Dtlrec != nil {
		return dtlrecOf(out), nil
	}
	r := dtlrecOf(envelope(out))
	r.Shown = shownOf(out, application.NextDtlrec)
	return r, nil
}

// Dltrec is a key on DLTREC.
func (h *ScreenHandler) Dltrec(ctx context.Context, req *pb.Nw100RDltrecRequest) (_ *pb.Nw100RDltrecResponse, err error) {
	ctx, done := h.enter(ctx, "Dltrec")
	defer func() { done(err) }()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	out, err := h.svc.Dltrec(ctx, application.KeyIn{Key: key, Lda: req.GetLda(), State: req.GetScreenState(),
		Fields: map[string]string{"d2conf": req.GetD2Conf()}})
	if err != nil {
		return nil, fail(err)
	}
	if out.Dltrec != nil {
		return dltrecOf(out), nil
	}
	r := dltrecOf(envelope(out))
	r.Shown = shownOf(out, application.NextDltrec)
	return r, nil
}

// Resume goes on after the CALL of the last response.
func (h *ScreenHandler) Resume(ctx context.Context, req *pb.Nw100RResumeRequest) (_ *pb.Nw100RResumeResponse, err error) {
	ctx, done := h.enter(ctx, "Resume")
	defer func() { done(err) }()
	in := application.ResumeIn{State: req.GetScreenState(), Lda: req.GetLda()}
	if ret := req.GetReturned(); ret != nil {
		switch {
		case ret.GetNw610R() != nil && ret.GetNw520R() != nil:
			return nil, fail(domain.ErrInvalidCallReturn())
		case ret.GetNw610R() != nil:
			in.Returned = &application.Returned{Program: application.ProgramNW610R, Lda: ret.GetNw610R().GetLda()}
		case ret.GetNw520R() != nil:
			in.Returned = &application.Returned{Program: application.ProgramNW520R, Pcust: ret.GetNw520R().GetPcust()}
		}
	}
	out, err := h.svc.Resume(ctx, in)
	if err != nil {
		return nil, fail(err)
	}
	return &pb.Nw100RResumeResponse{Status: statusOK, Message: out.Message, Next: out.Next, ReturnLda: out.Lda,
		ScreenState: out.State, Shown: shownOf(out, ""), Call: callOf(out.Call)}, nil
}

// ProgramHandler serves Nw100rService, the program's own rpc.
type ProgramHandler struct {
	pb.UnimplementedNw100RServiceServer
	svc *application.Service
}

// NewProgramHandler builds the handler of the program rpc.
func NewProgramHandler(svc *application.Service) *ProgramHandler { return &ProgramHandler{svc: svc} }

// Nw100R reports that the interactive program is available: its work is done by the
// screen rpcs, one key press each, so this rpc reads the customer file once.
func (h *ProgramHandler) Nw100R(ctx context.Context, _ *pb.Nw100RRequest) (*pb.Nw100RResponse, error) {
	ctx, span := tracer.Start(ctx, "Nw100rService/Nw100r")
	defer span.End()
	if err := h.svc.Ping(ctx); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return &pb.Nw100RResponse{Status: statusOK}, nil
}
