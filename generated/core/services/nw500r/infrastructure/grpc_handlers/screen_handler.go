package grpchandlers

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/protobuf/encoding/protojson"

	"milton_prism/core/services/nw500r/application"
	"milton_prism/core/services/nw500r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	pb "milton_prism/pkg/pb/gen/milton_prism/services/nw500r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

const (
	fmtSflctl = "SFLCTL"
	fmtSflrec = "SFLREC"
	fmtDtlrec = "DTLREC"
	fmtFmt01  = "FMT01"
	statusOK  = "OK"
)

// sealed is the screen_state: what the program keeps between screens plus the display station.
type sealed struct {
	S   domain.State       `json:"s"`
	Dev screenstate.Device `json:"v"`
}

// pageToken is the opaque page_token: the page and the rows as the screen showed them.
type pageToken struct {
	Kind  string       `json:"k"`
	Ptype string       `json:"p"`
	Page  int          `json:"n"`
	Rows  []domain.Row `json:"r"`
}

const tokenKind = "page"

// ScreenHandler serves Nw500rScreen.
type ScreenHandler struct {
	pb.UnimplementedNw500RScreenServer
	svc        *application.Service
	cfg        screenstate.Config
	formats    map[string]screenstate.Format
	descriptor []byte
	calls      *prometheus.CounterVec
}

// NewScreenHandler builds the screen handler. descriptor is the embedded DescribeScreen JSON;
// calls counts the screen calls by rpc (label "rpc").
func NewScreenHandler(svc *application.Service, cfg screenstate.Config, descriptor []byte, calls *prometheus.CounterVec) (*ScreenHandler, error) {
	formats, err := screenstate.FormatsFromDescriptor(descriptor)
	if err != nil {
		return nil, fmt.Errorf("screen descriptor: %w", err)
	}
	var d pb.ScreenDescriptor
	if err := protojson.Unmarshal(descriptor, &d); err != nil {
		return nil, fmt.Errorf("screen descriptor: %w", err)
	}
	return &ScreenHandler{svc: svc, cfg: cfg, formats: formats, descriptor: descriptor, calls: calls}, nil
}

func (h *ScreenHandler) count(rpc string) {
	if h.calls != nil {
		h.calls.WithLabelValues(rpc).Inc()
	}
}

// DescribeScreen returns the platform's descriptor unchanged.
func (h *ScreenHandler) DescribeScreen(context.Context, *pb.Nw500RDescribeScreenRequest) (*pb.ScreenDescriptor, error) {
	h.count("DescribeScreen")
	var d pb.ScreenDescriptor
	if err := protojson.Unmarshal(h.descriptor, &d); err != nil {
		return nil, svcruntime.StatusError(fmt.Errorf("descriptor: %w", err))
	}
	return &d, nil
}

// ---- common helpers ----

func domainKey(k pb.Nw500RKey) domain.Key {
	switch k {
	case pb.Nw500RKey_NW500R_KEY_CF03:
		return domain.KeyCF03
	case pb.Nw500RKey_NW500R_KEY_CF06:
		return domain.KeyCF06
	case pb.Nw500RKey_NW500R_KEY_CF12:
		return domain.KeyCF12
	}
	return domain.KeyEnter
}

func (h *ScreenHandler) seal(v any) (string, error) {
	s, err := screenstate.Seal(h.cfg, v)
	if err != nil {
		return "", fmt.Errorf("seal screen state: %w", err)
	}
	return s, nil
}

func (h *ScreenHandler) sealState(s sealed) (string, error) { return h.seal(s) }

// open reads the sealed state; started is true when the state is empty (the program starts).
func (h *ScreenHandler) open(raw, ptype string) (sl sealed, started bool, err error) {
	if err := domain.ValidatePtype(ptype); err != nil {
		return sealed{}, false, err
	}
	sl, err = screenstate.Open[sealed](h.cfg, raw)
	switch {
	case errors.Is(err, screenstate.ErrEmpty):
		return sealed{}, true, nil
	case err != nil:
		return sealed{}, false, domain.InvalidArgument(domain.CodeInvalidState, "Failure_State_Invalid: the screen_state was not issued by this service or was changed")
	}
	if strings.TrimRight(sl.S.Ptype, " ") != strings.TrimRight(ptype, " ") {
		return sealed{}, false, domain.InvalidArgument(domain.CodeInvalidState, "Failure_State_Invalid: ptype differs from the one the screen_state was issued for")
	}
	return sl, false, nil
}

func checkLen(field string, n int, v string) error {
	if !domain.Fits(n, v) {
		return domain.InvalidArgument(domain.CodeInvalidField, fmt.Sprintf("Failure_Field_Too_Long: %s must be at most %d characters", field, n))
	}
	return nil
}

// refusal answers a display station refusal with the sealed state that holds the refused input.
func (h *ScreenHandler) refusal(sl sealed, err error) (error, bool) {
	var r *screenstate.Refusal
	if !errors.As(err, &r) {
		return nil, false
	}
	sl.Dev = r.Device
	str, serr := h.sealState(sl)
	if serr != nil {
		return svcruntime.StatusError(serr), true
	}
	return screengrpc.Refused(r, str), true
}

// wrote records the output operation of the screen the program wrote.
func wrote(dev screenstate.Device, scr domain.Screen) screenstate.Device {
	switch scr.Next {
	case domain.NextList:
		dev = dev.Wrote(fmtFmt01, nil).Wrote(fmtSflctl, nil)
		return dev.Wrote(fmtSflrec, nil) // SFLCLR and reload drop the changed rows
	case domain.NextDetail:
		d := scr.Detail
		v := map[string]string{"d1code": d.D1.Code, "d1desc": d.D1.Desc, "d1alt1": d.D1.Alt1, "d1alt2": d.D1.Alt2}
		if d.Headings.Ind61 {
			v["d1alt1"] = "" // DSPATR(ND): written blank
		}
		if d.Headings.Ind62 {
			v["d1alt2"] = ""
		}
		return dev.Wrote(fmtDtlrec, v)
	}
	return dev
}

func rowMap(r domain.Row) map[string]string {
	return map[string]string{"s1opt": r.Opt, "s1code": r.Code, "s1desc": r.Desc, "s1alt": r.Alt}
}

func options(rows []map[string]string) []domain.Option {
	var out []domain.Option
	for _, m := range rows {
		out = append(out, domain.Option{Opt: m["s1opt"], Code: m["s1code"]})
	}
	return out
}

// listPress runs a key of the list screen with the changed rows the display station holds.
func (h *ScreenHandler) listPress(ctx context.Context, sl sealed, key domain.Key) (domain.Screen, sealed, error) {
	dev, changed := sl.Dev.ChangedRows(fmtSflrec) // the program's READC loop
	scr, err := h.svc.ListKey(ctx, sl.S, key, options(changed))
	if err != nil {
		return domain.Screen{}, sealed{}, err
	}
	return scr, sealed{S: scr.State, Dev: wrote(dev, scr)}, nil
}

func (h *ScreenHandler) start(ctx context.Context, ptype string) (domain.Screen, sealed, error) {
	scr, err := h.svc.Start(ctx, ptype)
	if err != nil {
		return domain.Screen{}, sealed{}, err
	}
	return scr, sealed{S: scr.State, Dev: wrote(screenstate.Device{}, scr)}, nil
}

// ---- Fmt01 and Sflctl: the list screen's own keys ----

// Fmt01 is the overlay record of the list screen: the program writes it, and the key that
// answers it is the key of the list's EXFMT, so it behaves as Sflctl.
func (h *ScreenHandler) Fmt01(ctx context.Context, req *pb.Nw500RFmt01Request) (*pb.Nw500RFmt01Response, error) {
	h.count("Fmt01")
	scr, sl, err := h.listCall(ctx, req.GetPtype(), req.GetScreenState(), req.GetKey())
	if err != nil {
		return nil, h.fail(err, sl)
	}
	str, err := h.sealState(sl)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	out := &pb.Nw500RFmt01Response{Status: statusOK, Message: strings.TrimRight(scr.Msglin, " "), Next: string(scr.Next), ScreenState: str}
	if scr.Next == domain.NextReturn {
		out.ReturnPtype = req.GetPtype()
		return out, nil
	}
	if scr.Next == domain.NextList {
		out.Msglin = domain.Fit(domain.MsgLinLn, scr.Msglin)
	}
	out.Shown, err = h.shown(scr, str, req.GetPtype())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return out, nil
}

// Sflctl is the key pressed on the list screen.
func (h *ScreenHandler) Sflctl(ctx context.Context, req *pb.Nw500RSflctlRequest) (*pb.Nw500RSflctlResponse, error) {
	h.count("Sflctl")
	scr, sl, err := h.listCall(ctx, req.GetPtype(), req.GetScreenState(), req.GetKey())
	if err != nil {
		return nil, h.fail(err, sl)
	}
	str, err := h.sealState(sl)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	switch scr.Next {
	case domain.NextList:
		out, err := h.sflctlResponse(scr, str)
		if err != nil {
			return nil, svcruntime.StatusError(err)
		}
		return out, nil
	case domain.NextReturn:
		return &pb.Nw500RSflctlResponse{Status: statusOK, Next: string(scr.Next), ReturnPtype: req.GetPtype(), ScreenState: str}, nil
	}
	out := &pb.Nw500RSflctlResponse{Status: statusOK, Next: string(scr.Next), ScreenState: str}
	out.Shown, err = h.shown(scr, str, req.GetPtype())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return out, nil
}

// fail maps an error to the status the caller gets; a display station refusal keeps its state.
func (h *ScreenHandler) fail(err error, sl sealed) error {
	if rerr, ok := h.refusal(sl, err); ok {
		return rerr
	}
	return svcruntime.StatusError(err)
}

// listCall opens the state and runs the key on the list screen (or starts the program).
func (h *ScreenHandler) listCall(ctx context.Context, ptype, raw string, k pb.Nw500RKey) (domain.Screen, sealed, error) {
	sl, started, err := h.open(raw, ptype)
	if err != nil {
		return domain.Screen{}, sealed{}, err
	}
	if started { // the program starts: initialisation and subfile load; the key is not read
		return h.start(ctx, ptype)
	}
	if sl.S.Mode != domain.ModeList {
		return domain.Screen{}, sealed{}, domain.WrongScreen()
	}
	key := domainKey(k)
	dev, _, err := sl.Dev.Receive(h.formats[fmtSflctl], k.String(), nil)
	if err != nil {
		return domain.Screen{}, sl, err
	}
	sl.Dev = dev
	return h.listPress(ctx, sl, key)
}

// ---- Sflrec ----

// Sflrec shows a page of the subfile, or acts on the rows the user changed on it.
func (h *ScreenHandler) Sflrec(ctx context.Context, req *pb.Nw500RSflrecRequest) (*pb.Nw500RSflrecResponse, error) {
	h.count("Sflrec")
	sl, started, err := h.open(req.GetScreenState(), req.GetPtype())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	if started {
		scr, sl, err := h.start(ctx, req.GetPtype())
		if err != nil {
			return nil, svcruntime.StatusError(err)
		}
		return h.sflrecFromScreen(scr, sl, req.GetPtype())
	}
	if sl.S.Mode != domain.ModeList {
		return nil, svcruntime.StatusError(domain.WrongScreen())
	}
	key := domainKey(req.GetKey())
	if len(req.GetRows()) == 0 && key == domain.KeyEnter {
		return h.sflrecPage(ctx, req)
	}
	// Rows changed, or a key other than Enter: the key of the list's EXFMT, as Sflctl.
	var written []map[string]string
	if len(req.GetRows()) > 0 {
		tok, err := h.openToken(req.GetPageToken(), req.GetPtype())
		if err != nil {
			return nil, svcruntime.StatusError(err)
		}
		if len(req.GetRows()) > len(tok.Rows) {
			return nil, svcruntime.StatusError(domain.InvalidArgument(domain.CodeInvalidField, fmt.Sprintf("Failure_Rows_Too_Many: the page holds %d rows", len(tok.Rows))))
		}
		sent := make([]map[string]string, len(req.GetRows()))
		for i, r := range req.GetRows() {
			if err := checkLen("s1opt", domain.OptLen, r.GetS1Opt()); err != nil {
				return nil, svcruntime.StatusError(err)
			}
			written = append(written, rowMap(tok.Rows[i]))
			sent[i] = map[string]string{"s1opt": r.GetS1Opt()}
		}
		sl.Dev, err = sl.Dev.ReceiveRows(h.formats[fmtSflrec], req.GetKey().String(), written, sent)
		if err != nil {
			return nil, h.fail(err, sl)
		}
	}
	var ctlErr error
	sl.Dev, _, ctlErr = sl.Dev.Receive(h.formats[fmtSflctl], req.GetKey().String(), nil)
	if ctlErr != nil {
		return nil, svcruntime.StatusError(ctlErr)
	}
	scr, nsl, err := h.listPress(ctx, sl, key)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return h.sflrecFromScreen(scr, nsl, req.GetPtype())
}

func (h *ScreenHandler) sflrecFromScreen(scr domain.Screen, sl sealed, ptype string) (*pb.Nw500RSflrecResponse, error) {
	str, err := h.sealState(sl)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	out := &pb.Nw500RSflrecResponse{Status: statusOK, Next: string(scr.Next), ScreenState: str, PageSize: domain.PageSize}
	if scr.Next == domain.NextReturn {
		out.ReturnPtype = ptype
		return out, nil
	}
	if scr.Next == domain.NextList {
		out.Message = strings.TrimRight(scr.Msglin, " ")
		if err := h.fillPage(out, ptype, scr.List.Rows, 0); err != nil {
			return nil, svcruntime.StatusError(err)
		}
	}
	out.Shown, err = h.shown(scr, str, ptype)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return out, nil
}

// sflrecPage shows the page the token names (no state change): the list is read again.
func (h *ScreenHandler) sflrecPage(ctx context.Context, req *pb.Nw500RSflrecRequest) (*pb.Nw500RSflrecResponse, error) {
	tok, err := h.openToken(req.GetPageToken(), req.GetPtype())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	v, err := h.svc.List(ctx, req.GetPtype())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	page, msg := tok.Page, ""
	if last := lastPage(len(v.Rows)); page > last {
		page, msg = last, domain.MsgPastEnd
	}
	out := &pb.Nw500RSflrecResponse{Status: statusOK, Message: msg, Next: string(domain.NextList), ScreenState: req.GetScreenState(), PageSize: domain.PageSize}
	if err := h.fillPage(out, req.GetPtype(), v.Rows, page); err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return out, nil
}

func lastPage(n int) int {
	if n == 0 {
		return 0
	}
	return (n - 1) / domain.PageSize
}

func pageRows(rows []domain.Row, page int) []domain.Row {
	lo := page * domain.PageSize
	if lo >= len(rows) {
		return nil
	}
	return rows[lo:min(lo+domain.PageSize, len(rows))]
}

func (h *ScreenHandler) fillPage(out *pb.Nw500RSflrecResponse, ptype string, all []domain.Row, page int) error {
	for _, r := range pageRows(all, page) {
		out.Rows = append(out.Rows, rowToPB(r))
	}
	out.EndOfList = page >= lastPage(len(all))
	if !out.EndOfList {
		next, err := h.makeToken(ptype, page+1, pageRows(all, page+1))
		if err != nil {
			return err
		}
		out.NextPageToken = next
	}
	return nil
}

func rowToPB(r domain.Row) *pb.Nw500RSflrecRow {
	return &pb.Nw500RSflrecRow{S1Opt: r.Opt, S1Code: r.Code, S1Desc: r.Desc, S1Alt: r.Alt}
}

func (h *ScreenHandler) makeToken(ptype string, page int, rows []domain.Row) (string, error) {
	return h.seal(pageToken{Kind: tokenKind, Ptype: ptype, Page: page, Rows: rows})
}

func (h *ScreenHandler) openToken(raw, ptype string) (pageToken, error) {
	if raw == "" {
		return pageToken{}, domain.InvalidArgument(domain.CodeInvalidState, "Failure_Page_Token_Required: page_token is required")
	}
	tok, err := screenstate.Open[pageToken](h.cfg, raw)
	if err != nil || tok.Kind != tokenKind || tok.Page < 0 ||
		strings.TrimRight(tok.Ptype, " ") != strings.TrimRight(ptype, " ") {
		return pageToken{}, domain.InvalidArgument(domain.CodeInvalidState, "Failure_Page_Token_Invalid: the page_token was not issued by this service for this ptype")
	}
	return tok, nil
}

// ---- Dtlrec ----

// Dtlrec is the key pressed on the change or add screen.
func (h *ScreenHandler) Dtlrec(ctx context.Context, req *pb.Nw500RDtlrecRequest) (*pb.Nw500RDtlrecResponse, error) {
	h.count("Dtlrec")
	sl, started, err := h.open(req.GetScreenState(), req.GetPtype())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	var scr domain.Screen
	if started { // the program starts and shows its first screen
		scr, sl, err = h.start(ctx, req.GetPtype())
		if err != nil {
			return nil, svcruntime.StatusError(err)
		}
	} else {
		scr, sl, err = h.detailPress(ctx, sl, req)
		if err != nil {
			return nil, h.fail(err, sl)
		}
	}
	str, err := h.sealState(sl)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	switch scr.Next {
	case domain.NextDetail:
		return dtlrecResponse(scr, str), nil
	case domain.NextReturn:
		return &pb.Nw500RDtlrecResponse{Status: statusOK, Next: string(scr.Next), ReturnPtype: req.GetPtype(), ScreenState: str}, nil
	}
	out := &pb.Nw500RDtlrecResponse{Status: statusOK, Next: string(scr.Next), ScreenState: str}
	out.Shown, err = h.shown(scr, str, req.GetPtype())
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return out, nil
}

func (h *ScreenHandler) detailPress(ctx context.Context, sl sealed, req *pb.Nw500RDtlrecRequest) (domain.Screen, sealed, error) {
	if sl.S.Mode != domain.ModeChange && sl.S.Mode != domain.ModeAdd {
		return domain.Screen{}, sl, domain.WrongScreen()
	}
	for _, f := range []struct {
		name string
		n    int
		v    string
	}{{"d1code", domain.CodeLen, req.GetD1Code()}, {"d1desc", domain.DescLen, req.GetD1Desc()},
		{"d1alt1", domain.Alt1Len, req.GetD1Alt1()}, {"d1alt2", domain.Alt2Len, req.GetD1Alt2()}} {
		if err := checkLen(f.name, f.n, f.v); err != nil {
			return domain.Screen{}, sl, err
		}
	}
	sent := map[string]string{"d1code": req.GetD1Code(), "d1desc": req.GetD1Desc(), "d1alt1": req.GetD1Alt1(), "d1alt2": req.GetD1Alt2()}
	dev, in, err := sl.Dev.Receive(h.formats[fmtDtlrec], req.GetKey().String(), sent)
	if err != nil {
		return domain.Screen{}, sl, err
	}
	// Every response indicator of the format is off after the read (the display station turns ERRMSG's off).
	scr, err := h.svc.DetailKey(ctx, sl.S, domainKey(req.GetKey()),
		domain.Detail{Code: in["d1code"], Desc: in["d1desc"], Alt1: in["d1alt1"], Alt2: in["d1alt2"]})
	if err != nil {
		sl.Dev = dev
		return domain.Screen{}, sl, err
	}
	return scr, sealed{S: scr.State, Dev: wrote(dev, scr)}, nil
}

// ---- responses ----

func (h *ScreenHandler) shown(scr domain.Screen, str, ptype string) (*pb.Nw500RShown, error) {
	switch scr.Next {
	case domain.NextList:
		r, err := h.sflctlResponse(scr, str)
		if err != nil {
			return nil, err
		}
		return &pb.Nw500RShown{Sflctl: r}, nil
	case domain.NextDetail:
		return &pb.Nw500RShown{Dtlrec: dtlrecResponse(scr, str)}, nil
	}
	return nil, nil
}

func (h *ScreenHandler) sflctlResponse(scr domain.Screen, str string) (*pb.Nw500RSflctlResponse, error) {
	if scr.List == nil {
		return nil, domainerr.New(domainerr.Internal, "list screen without a list")
	}
	tok, err := h.makeToken(scr.State.Ptype, 0, pageRows(scr.List.Rows, 0))
	if err != nil {
		return nil, err
	}
	hd := scr.List.Headings
	return &pb.Nw500RSflctlResponse{
		Status: statusOK, Message: strings.TrimRight(scr.Msglin, " "), Next: string(domain.NextList),
		C1Titl: hd.Title, C1Type: hd.Type, C1Alth: hd.AltHead, PageToken: tok,
		Ind_31: len(scr.List.Rows) > 0, Ind_32: true, Ind_33: false, Ind_34: true,
		ScreenState: str,
	}, nil
}

func dtlrecResponse(scr domain.Screen, str string) *pb.Nw500RDtlrecResponse {
	d := scr.Detail
	msg := d.ErrMsg()
	if msg == "" {
		msg = scr.Message
	}
	out := &pb.Nw500RDtlrecResponse{
		Status: statusOK, Message: msg, Next: string(domain.NextDetail),
		D1Titl: d.Headings.Title, D1Mode: d.Mode, D1Code: d.D1.Code, D1Desc: d.D1.Desc,
		D1L1: d.Headings.L1, D1Alt1: d.D1.Alt1, D1L2: d.Headings.L2, D1Alt2: d.D1.Alt2,
		Ind_40: scr.State.Mode == domain.ModeChange,
		Ind_51: d.Ind51, Ind_55: d.Ind55, Ind_56: d.Ind56, Ind_58: d.Ind58,
		Ind_61: d.Headings.Ind61, Ind_62: d.Headings.Ind62,
		ScreenState: str,
	}
	if d.Headings.Ind61 { // DSPATR(ND): not shown, never returned
		out.D1L1, out.D1Alt1 = "", ""
	}
	if d.Headings.Ind62 {
		out.D1L2, out.D1Alt2 = "", ""
	}
	return out
}
