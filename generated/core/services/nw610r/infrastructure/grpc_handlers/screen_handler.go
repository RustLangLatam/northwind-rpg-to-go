// Package grpc_handlers maps the wire messages to the application's types and back.
package grpc_handlers

import (
	"context"
	"errors"

	cobolnum "github.com/RustLangLatam/cobolnum-go"
	"go.opentelemetry.io/otel"
	"google.golang.org/protobuf/encoding/protojson"

	"milton_prism/core/services/nw610r/application"
	"milton_prism/core/services/nw610r/domain"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw610r/v1"
	"milton_prism/pkg/screenstate/screengrpc"
)

var tracer = otel.Tracer("nw610r/handler")

const statusOK = "OK"

// ScreenHandler serves Nw610rScreen.
type ScreenHandler struct {
	pb.UnimplementedNw610RScreenServer
	svc *application.Service
}

// NewScreenHandler builds the handler.
func NewScreenHandler(svc *application.Service) *ScreenHandler { return &ScreenHandler{svc: svc} }

func keyOf(k pb.Nw610RKey) (application.Key, error) {
	switch k {
	case pb.Nw610RKey_NW610R_KEY_ENTER:
		return application.KeyEnter, nil
	case pb.Nw610RKey_NW610R_KEY_CF03:
		return application.KeyCF03, nil
	case pb.Nw610RKey_NW610R_KEY_CF12:
		return application.KeyCF12, nil
	case pb.Nw610RKey_NW610R_KEY_CF05:
		return application.KeyCF05, nil
	}
	return 0, domain.InvalidArgument(domain.CodeInvalidKey, "key is Enter, CF03, CF12 or CF05")
}

// fail maps an application error: a display-station refusal keeps its own status.
func fail(err error) error {
	var ref *application.RefusedError
	if errors.As(err, &ref) {
		return screengrpc.Refused(ref.Refusal, ref.Sealed)
	}
	return svcruntime.StatusError(err)
}

// DescribeScreen returns the platform's descriptor unchanged.
func (h *ScreenHandler) DescribeScreen(ctx context.Context, _ *pb.Nw610RDescribeScreenRequest) (*pb.ScreenDescriptor, error) {
	_, span := tracer.Start(ctx, "nw610r.DescribeScreen")
	defer span.End()
	var d pb.ScreenDescriptor
	if err := protojson.Unmarshal(h.svc.Descriptor(), &d); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return &d, nil
}

func toInt(d cobolnum.Dec) (int64, error) { return application.Atoi64(d) }

func spooled(r application.Result) []*pb.SpooledFile {
	var out []*pb.SpooledFile
	for _, s := range r.Spooled {
		out = append(out, &pb.SpooledFile{Program: s.Program, Splfname: s.Splfname, Records: int32(s.Records)})
	}
	return out
}

func sflctlMsg(r application.Result) *pb.Nw610RSflctlResponse {
	v := r.Sflctl
	return &pb.Nw610RSflctlResponse{Status: statusOK, Message: r.Message, Next: r.Next, C1Cust: v.C1Cust,
		PageToken: v.PageToken, Ind_31: v.Ind31, Ind_32: v.Ind32, Ind_33: v.Ind33, Ind_34: v.Ind34, ScreenState: r.State}
}

func dspftrMsg(r application.Result) *pb.Nw610RDspftrResponse {
	f := r.Linctl.Footer
	return &pb.Nw610RDspftrResponse{Status: statusOK, Next: r.Next, D1Tot: f.Items.Plain(),
		D1Frt: f.Freight.Plain(), D1Tots: f.Stored.Plain(), ScreenState: r.State}
}

func linctlMsg(r application.Result) (*pb.Nw610RLinctlResponse, error) {
	v := r.Linctl
	out := &pb.Nw610RLinctlResponse{Status: statusOK, Message: r.Message, Next: r.Next, D1Cust: rtrim(v.Customer),
		D1Cnam: rtrim(v.CustName), D1Stat: rtrim(v.Status), D1Snam: rtrim(v.ShipName), D1Sadr: rtrim(v.ShipAddr),
		D1Scty: rtrim(v.ShipCity), D1Scnt: rtrim(v.ShipCn), D1Shpv: rtrim(v.ShipVia), PageToken: v.PageToken,
		Ind_35: v.Ind35, Ind_36: v.Ind36, Ind_37: v.Ind37, Ind_38: v.Ind38, ScreenState: r.State,
		Shown: &pb.Nw610RShown{Dspftr: dspftrMsg(r)}}
	var err error
	if out.D1Ord, err = toInt(v.Order); err != nil {
		return nil, err
	}
	if out.D1Odat, err = toInt(v.Ordered); err != nil {
		return nil, err
	}
	if out.D1Rdat, err = toInt(v.Required); err != nil {
		return nil, err
	}
	if out.D1Sdat, err = toInt(v.Shipped); err != nil {
		return nil, err
	}
	return out, nil
}

// shownOf is the screen the program shows next when it is not the rpc's own format.
func shownOf(r application.Result) (*pb.Nw610RShown, error) {
	switch {
	case r.Next == application.NextSflctl && r.Sflctl != nil:
		return &pb.Nw610RShown{Sflctl: sflctlMsg(r)}, nil
	case r.Next == application.NextLinctl && r.Linctl != nil:
		l, err := linctlMsg(r)
		if err != nil {
			return nil, err
		}
		return &pb.Nw610RShown{Linctl: l}, nil
	}
	return nil, nil
}

func rtrim(s string) string {
	n := len(s)
	for n > 0 && s[n-1] == ' ' {
		n--
	}
	return s[:n]
}

// Fmt01 is the program's start: FMT01 is written, never read.
func (h *ScreenHandler) Fmt01(ctx context.Context, req *pb.Nw610RFmt01Request) (*pb.Nw610RFmt01Response, error) {
	ctx, span := tracer.Start(ctx, "nw610r.Fmt01")
	defer span.End()
	rep, err := h.svc.Fmt01(ctx, req.GetLda(), req.GetScreenState())
	if err != nil {
		return nil, fail(err)
	}
	shown, err := shownOf(rep.Result)
	if err != nil {
		return nil, fail(err)
	}
	return &pb.Nw610RFmt01Response{Status: statusOK, Message: rep.Message, Next: rep.Next, Msglin: rep.Msglin,
		ScreenState: rep.State, Shown: shown, Spooled: spooled(rep.Result)}, nil
}

// Sflctl is the user's key on SFLCTL.
func (h *ScreenHandler) Sflctl(ctx context.Context, req *pb.Nw610RSflctlRequest) (*pb.Nw610RSflctlResponse, error) {
	ctx, span := tracer.Start(ctx, "nw610r.Sflctl")
	defer span.End()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	rep, err := h.svc.Sflctl(ctx, application.SflctlIn{Key: key, C1Cust: req.GetC1Cust(), Lda: req.GetLda(), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	var out *pb.Nw610RSflctlResponse
	if rep.Next == application.NextSflctl && rep.Sflctl != nil {
		out = sflctlMsg(rep.Result)
	} else {
		out = &pb.Nw610RSflctlResponse{Status: statusOK, Message: rep.Message, Next: rep.Next, ScreenState: rep.State}
		if out.Shown, err = shownOf(rep.Result); err != nil {
			return nil, fail(err)
		}
	}
	out.Spooled = spooled(rep.Result)
	return out, nil
}

func sflRowMsg(r application.SflRow) (*pb.Nw610RSflrecRow, error) {
	ord, err := toInt(r.Order)
	if err != nil {
		return nil, err
	}
	odat, err := toInt(r.Ordered)
	if err != nil {
		return nil, err
	}
	return &pb.Nw610RSflrecRow{S1Opt: "", S1Ord: ord, S1Cust: rtrim(r.Customer), S1Cnam: rtrim(r.CustName),
		S1Odat: odat, S1Stat: rtrim(r.Status), S1Totl: r.Total.Plain()}, nil
}

// Sflrec is a page request or the user's key with the subfile rows.
func (h *ScreenHandler) Sflrec(ctx context.Context, req *pb.Nw610RSflrecRequest) (*pb.Nw610RSflrecResponse, error) {
	ctx, span := tracer.Start(ctx, "nw610r.Sflrec")
	defer span.End()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	in := application.SflrecIn{Key: key, PageToken: req.GetPageToken(), Lda: req.GetLda(), State: req.GetScreenState()}
	for _, r := range req.GetRows() {
		in.Options = append(in.Options, r.GetS1Opt())
	}
	rep, err := h.svc.Sflrec(ctx, in)
	if err != nil {
		return nil, fail(err)
	}
	out := &pb.Nw610RSflrecResponse{Status: statusOK, Message: rep.Message, Next: rep.Next, ScreenState: rep.State,
		Spooled: spooled(rep.Result)}
	if rep.Sfl != nil {
		out.PageSize = domain.SflPageSize
		out.NextPageToken = rep.Sfl.NextToken
		out.EndOfList = rep.Sfl.End
		for _, r := range rep.Sfl.Rows {
			m, err := sflRowMsg(r)
			if err != nil {
				return nil, fail(err)
			}
			out.Rows = append(out.Rows, m)
		}
	}
	if rep.Next != application.NextSflctl {
		if out.Shown, err = shownOf(rep.Result); err != nil {
			return nil, fail(err)
		}
	}
	return out, nil
}

// Linctl is the user's key on LINCTL.
func (h *ScreenHandler) Linctl(ctx context.Context, req *pb.Nw610RLinctlRequest) (*pb.Nw610RLinctlResponse, error) {
	ctx, span := tracer.Start(ctx, "nw610r.Linctl")
	defer span.End()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	rep, err := h.svc.Linctl(ctx, key, req.GetLda(), req.GetScreenState())
	if err != nil {
		return nil, fail(err)
	}
	var out *pb.Nw610RLinctlResponse
	if rep.Next == application.NextLinctl && rep.Linctl != nil {
		out, err = linctlMsg(rep.Result)
		if err != nil {
			return nil, fail(err)
		}
	} else {
		out = &pb.Nw610RLinctlResponse{Status: statusOK, Message: rep.Message, Next: rep.Next, ScreenState: rep.State}
		if out.Shown, err = shownOf(rep.Result); err != nil {
			return nil, fail(err)
		}
	}
	out.Spooled = spooled(rep.Result)
	return out, nil
}

func linRowMsg(r application.LinRow) (*pb.Nw610RLinsflRow, error) {
	var out pb.Nw610RLinsflRow
	var err error
	if out.L1Lin, err = toInt(r.Line); err != nil {
		return nil, err
	}
	if out.L1Prd, err = toInt(r.Product); err != nil {
		return nil, err
	}
	if out.L1Qty, err = toInt(r.Quantity); err != nil {
		return nil, err
	}
	out.L1Name, out.L1Pric, out.L1Disc, out.L1Ext = rtrim(r.Name), r.Price.Plain(), r.Discount.Plain(), r.Extended.Plain()
	return &out, nil
}

// Linsfl is a page request on LINSFL or a command key.
func (h *ScreenHandler) Linsfl(ctx context.Context, req *pb.Nw610RLinsflRequest) (*pb.Nw610RLinsflResponse, error) {
	ctx, span := tracer.Start(ctx, "nw610r.Linsfl")
	defer span.End()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	rep, err := h.svc.Linsfl(ctx, application.LinsflIn{Key: key, PageToken: req.GetPageToken(), Lda: req.GetLda(), State: req.GetScreenState()})
	if err != nil {
		return nil, fail(err)
	}
	out := &pb.Nw610RLinsflResponse{Status: statusOK, Message: rep.Message, Next: rep.Next, ScreenState: rep.State,
		Spooled: spooled(rep.Result)}
	if rep.Lin != nil {
		out.PageSize = domain.LinPageSize
		out.NextPageToken = rep.Lin.NextToken
		out.EndOfList = rep.Lin.End
		for _, r := range rep.Lin.Rows {
			m, err := linRowMsg(r)
			if err != nil {
				return nil, fail(err)
			}
			out.Rows = append(out.Rows, m)
		}
	}
	if rep.Lin == nil || rep.Next != application.NextLinctl {
		if out.Shown, err = shownOf(rep.Result); err != nil {
			return nil, fail(err)
		}
	}
	return out, nil
}

// Dspftr is the DSPFTR overlay of LINCTL: a key on it is the key on LINCTL.
func (h *ScreenHandler) Dspftr(ctx context.Context, req *pb.Nw610RDspftrRequest) (*pb.Nw610RDspftrResponse, error) {
	ctx, span := tracer.Start(ctx, "nw610r.Dspftr")
	defer span.End()
	key, err := keyOf(req.GetKey())
	if err != nil {
		return nil, fail(err)
	}
	rep, err := h.svc.Dspftr(ctx, key, req.GetLda(), req.GetScreenState())
	if err != nil {
		return nil, fail(err)
	}
	var out *pb.Nw610RDspftrResponse
	if rep.Next == application.NextLinctl && rep.Linctl != nil {
		out = dspftrMsg(rep.Result)
	} else {
		out = &pb.Nw610RDspftrResponse{Status: statusOK, Message: rep.Message, Next: rep.Next, ScreenState: rep.State}
	}
	if out.Shown, err = shownOf(rep.Result); err != nil {
		return nil, fail(err)
	}
	out.Spooled = spooled(rep.Result)
	return out, nil
}
