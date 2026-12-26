package grpchandlers

import (
	"context"
	"errors"
	"strconv"

	"go.opentelemetry.io/otel"
	"google.golang.org/protobuf/encoding/protojson"

	"milton_prism/core/services/nw600r/application"
	"milton_prism/core/services/nw600r/domain"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw600r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

const statusOK = "OK"

var tracer = otel.Tracer("nw600r/handler")

// PORT-NOTE: [Character fields are returned without their blank padding] The 5250 shows every
// field at its full length with trailing blanks; the wire carries the text without them, and
// the program's own blank-padded fields are restored on the way in. Leading blanks are kept.
//
// ScreenHandler is Nw600rScreen: the three screen rpcs of NW600D and the descriptor.
type ScreenHandler struct {
	pb.UnimplementedNw600RScreenServer
	svc        *application.Service
	cfg        screenstate.Config
	descriptor []byte
}

// NewScreenHandler builds the handler; descriptor is the embedded protojson ScreenDescriptor.
func NewScreenHandler(svc *application.Service, cfg screenstate.Config, descriptor []byte) *ScreenHandler {
	return &ScreenHandler{svc: svc, cfg: cfg, descriptor: descriptor}
}

// DescribeScreen returns the descriptor the platform derived from the DDS, unchanged.
func (h *ScreenHandler) DescribeScreen(ctx context.Context, _ *pb.Nw600RDescribeScreenRequest) (*pb.ScreenDescriptor, error) {
	_, span := tracer.Start(ctx, "Nw600rScreen.DescribeScreen")
	defer span.End()
	var d pb.ScreenDescriptor
	if err := protojson.Unmarshal(h.descriptor, &d); err != nil {
		return nil, svcruntime.StatusError(domain.Internal(err))
	}
	return &d, nil
}

// open reads the sealed state; started is true for the program's first call.
func (h *ScreenHandler) open(s string) (st application.State, started bool, err error) {
	st, err = screenstate.Open[application.State](h.cfg, s)
	switch {
	case errors.Is(err, screenstate.ErrEmpty):
		return application.State{}, true, nil
	case err != nil:
		return application.State{}, false, domain.InvalidState("the screen_state was not sealed by this service or was changed")
	}
	return st, false, nil
}

func (h *ScreenHandler) seal(st application.State) (string, error) {
	s, err := screenstate.Seal(h.cfg, st)
	if err != nil {
		return "", domain.Internal(err)
	}
	return s, nil
}

// fail maps an error to the wire: a display station refusal carries the new sealed state.
func (h *ScreenHandler) fail(st application.State, err error) error {
	var ref *screenstate.Refusal
	if errors.As(err, &ref) {
		st.Device = ref.Device
		sealed, serr := h.seal(st)
		if serr != nil {
			return svcruntime.StatusError(serr)
		}
		return screengrpc.Refused(ref, sealed)
	}
	return svcruntime.StatusError(err)
}

func key(k pb.Nw600RKey) (domain.Key, error) {
	switch k {
	case pb.Nw600RKey_NW600R_KEY_ENTER:
		return domain.KeyEnter, nil
	case pb.Nw600RKey_NW600R_KEY_CF03:
		return domain.KeyCF03, nil
	case pb.Nw600RKey_NW600R_KEY_CF12:
		return domain.KeyCF12, nil
	case pb.Nw600RKey_NW600R_KEY_CF04:
		return domain.KeyCF04, nil
	case pb.Nw600RKey_NW600R_KEY_CF10:
		return domain.KeyCF10, nil
	}
	return 0, domain.FieldRange("the key is not a key of NW600D")
}

// decimalOrZero is a numeric field the client left out: the 5250 input buffer holds zero.
func decimalOrZero(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

// parser converts the program's plain decimal text to wire integers; the first failure
// sticks.
type parser struct{ err error }

func (p *parser) i64(s string) int64 {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil && p.err == nil {
		p.err = domain.Internal(err)
	}
	return v
}

func hdrSent(req *pb.Nw600RHdrrecRequest) map[string]string {
	return map[string]string{
		"h1cust": req.GetH1Cust(), "h1emp": strconv.FormatInt(req.GetH1Emp(), 10),
		"h1odat": strconv.FormatInt(req.GetH1Odat(), 10), "h1rdat": strconv.FormatInt(req.GetH1Rdat(), 10),
		"h1shpv": req.GetH1Shpv(), "h1frt": decimalOrZero(req.GetH1Frt()), "h1snam": req.GetH1Snam(),
		"h1sadr": req.GetH1Sadr(), "h1scty": req.GetH1Scty(), "h1sreg": req.GetH1Sreg(),
		"h1spst": req.GetH1Spst(), "h1scnt": req.GetH1Scnt(),
	}
}

// Hdrrec is a key pressed on HDRREC.
func (h *ScreenHandler) Hdrrec(ctx context.Context, req *pb.Nw600RHdrrecRequest) (*pb.Nw600RHdrrecResponse, error) {
	ctx, span := tracer.Start(ctx, "Nw600rScreen.Hdrrec")
	defer span.End()
	st, started, err := h.open(req.GetScreenState())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	var res application.Result
	if started {
		// The program starts: NEWORD and the first screen, before anything is read.
		res, err = h.svc.Start()
	} else {
		k, kerr := key(req.GetKey())
		if kerr != nil {
			return nil, svcruntime.StatusError(kerr)
		}
		res, err = h.svc.Header(ctx, st, k, hdrSent(req))
	}
	if err != nil {
		return nil, h.fail(st, err)
	}
	out, err := h.hdrFields(res)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	out.Status, out.Next = statusOK, res.Next
	if res.Next == domain.FormatHeader {
		out.Message = res.Order.H1Msg
	} else if out.Shown, err = h.shown(res); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	if out.ScreenState, out.Call, err = h.tail(res); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	out.Spooled = spooled(res.Spooled)
	return out, nil
}

// Linrec is a key pressed on LINREC.
func (h *ScreenHandler) Linrec(ctx context.Context, req *pb.Nw600RLinrecRequest) (*pb.Nw600RLinrecResponse, error) {
	ctx, span := tracer.Start(ctx, "Nw600rScreen.Linrec")
	defer span.End()
	st, started, err := h.open(req.GetScreenState())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	var res application.Result
	if started {
		res, err = h.svc.Start()
	} else {
		k, kerr := key(req.GetKey())
		if kerr != nil {
			return nil, svcruntime.StatusError(kerr)
		}
		res, err = h.svc.Lines(ctx, st, k, linesSent(req))
	}
	if err != nil {
		return nil, h.fail(st, err)
	}
	out, err := h.linFields(res)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	out.Status, out.Next = statusOK, res.Next
	if res.Next == domain.FormatLines {
		out.Message = res.Order.L0Msg
	} else if out.Shown, err = h.shown(res); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	if out.ScreenState, out.Call, err = h.tail(res); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	out.Spooled = spooled(res.Spooled)
	return out, nil
}

// Resume goes on after the call to another screen program.
func (h *ScreenHandler) Resume(ctx context.Context, req *pb.Nw600RResumeRequest) (*pb.Nw600RResumeResponse, error) {
	ctx, span := tracer.Start(ctx, "Nw600rScreen.Resume")
	defer span.End()
	st, started, err := h.open(req.GetScreenState())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	if started {
		return nil, svcruntime.StatusError(domain.InvalidState("Resume needs the screen_state of the response that made the call"))
	}
	var ret domain.Call
	r := req.GetReturned()
	switch {
	case r.GetNw190R() != nil && r.GetNw490R() == nil:
		ret = domain.Call{Program: domain.CallNW190, Key: r.GetNw190R().GetPkey()}
	case r.GetNw490R() != nil && r.GetNw190R() == nil:
		ret = domain.Call{Program: domain.CallNW490, Product: strconv.FormatInt(int64(r.GetNw490R().GetPkey()), 10)}
	default:
		return nil, svcruntime.StatusError(domain.InvalidState("returned holds exactly one called program's parameters"))
	}
	res, err := h.svc.Resume(ctx, st, ret)
	if err != nil {
		return nil, h.fail(st, err)
	}
	out := &pb.Nw600RResumeResponse{Status: statusOK, Next: res.Next, Message: res.Message()}
	if out.Shown, err = h.shown(res); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	if out.ScreenState, out.Call, err = h.tail(res); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	out.Spooled = spooled(res.Spooled)
	return out, nil
}

// tail is what every response ends with: the sealed state and the call the program stopped at.
func (h *ScreenHandler) tail(res application.Result) (string, *pb.Nw600RCall, error) {
	sealed, err := h.seal(res.State)
	if err != nil {
		return "", nil, err
	}
	if res.Call == nil {
		return sealed, nil, nil
	}
	c, err := call(res.Call)
	return sealed, c, err
}

// shown is the screen the program shows next, filled as that format's own response would
// be; nothing when the program ends or stops at a call.
func (h *ScreenHandler) shown(res application.Result) (*pb.Nw600RShown, error) {
	switch res.Next {
	case domain.FormatHeader:
		r, err := h.hdrFields(res)
		if err != nil {
			return nil, err
		}
		r.Status, r.Next, r.Message = statusOK, res.Next, res.Order.H1Msg
		return &pb.Nw600RShown{Hdrrec: r}, nil
	case domain.FormatLines:
		r, err := h.linFields(res)
		if err != nil {
			return nil, err
		}
		r.Status, r.Next, r.Message = statusOK, res.Next, res.Order.L0Msg
		return &pb.Nw600RShown{Linrec: r}, nil
	}
	return nil, nil
}

func spooled(in []domain.Spool) []*pb.SpooledFile {
	var out []*pb.SpooledFile
	for _, s := range in {
		out = append(out, &pb.SpooledFile{Program: s.Program, Splfname: s.Name, Records: int32(s.Records)})
	}
	return out
}

func call(c *domain.Call) (*pb.Nw600RCall, error) {
	switch c.Program {
	case domain.CallNW190:
		return &pb.Nw600RCall{Nw190R: &pb.Nw600RCallNw190R{Pkey: c.Key}}, nil
	case domain.CallNW490:
		v, err := strconv.ParseInt(c.Product, 10, 32)
		if err != nil {
			return nil, domain.Internal(err)
		}
		return &pb.Nw600RCall{Nw490R: &pb.Nw600RCallNw490R{Pkey: int32(v)}}, nil
	}
	return nil, domain.Internal(errors.New("unknown call"))
}

// hdrFields maps the program's fields and indicators to the HDRREC response.
func (h *ScreenHandler) hdrFields(res application.Result) (*pb.Nw600RHdrrecResponse, error) {
	v := application.HeaderValues(res.Order)
	o := res.Order
	var p parser
	out := &pb.Nw600RHdrrecResponse{
		H1Ord: p.i64(v["h1ord"]), H1Cust: v["h1cust"], H1Emp: p.i64(v["h1emp"]), H1Odat: p.i64(v["h1odat"]),
		H1Rdat: p.i64(v["h1rdat"]), H1Shpv: v["h1shpv"], H1Frt: v["h1frt"], H1Cnam: v["h1cnam"],
		H1Enam: v["h1enam"], H1Shpn: v["h1shpn"], H1Snam: v["h1snam"], H1Sadr: v["h1sadr"],
		H1Scty: v["h1scty"], H1Sreg: v["h1sreg"], H1Spst: v["h1spst"], H1Scnt: v["h1scnt"], H1Msg: v["h1msg"],
		Ind_51: o.CustomerError, Ind_52: o.EmployeeError, Ind_53: o.OrderDateError,
		Ind_54: o.RequiredDateError, Ind_55: o.ShipViaError,
	}
	return out, p.err
}

// linFields maps the program's fields and indicators to the LINREC response.
func (h *ScreenHandler) linFields(res application.Result) (*pb.Nw600RLinrecResponse, error) {
	v := application.LinesValues(res.Order)
	var p parser
	out := &pb.Nw600RLinrecResponse{
		L0Cust: v["l0cust"], L0Cnam: v["l0cnam"], L0Tot: v["l0tot"], L0Frt: v["l0frt"], L0Prt: v["l0prt"], L0Msg: v["l0msg"],
	}
	setLines(out, v, &p)
	setLineIndicators(out, res.Order.LineInd)
	return out, p.err
}
