// Package grpc_handlers maps the wire messages to the application and back.
package grpc_handlers

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	cobolnum "github.com/RustLangLatam/cobolnum-go"
	"go.opentelemetry.io/otel"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"milton_prism/core/services/nw490r/application"
	"milton_prism/core/services/nw490r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	nw490rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw490r/v1"
	"milton_prism/pkg/screenstate"
	"milton_prism/pkg/screenstate/screengrpc"
)

const (
	formatCtl = "W1CTL"
	formatSfl = "W1SFL"
	statusOK  = "OK"
	nextCtl   = "W1CTL"
	nextRet   = "return"
	// msgPastEnd is the system message for a page request outside the list.
	msgPastEnd = "Roll up or down past the first or last record."
)

// state is what the RPG program keeps in its fields between two screens, sealed in
// screen_state: the display station's buffers, SVPOS and indicator 31.
type state struct {
	Dev   screenstate.Device `json:"dev"`
	SvPos string             `json:"svpos"`
	// Ind31 is indicator 31 (SFLDSP) as the last LOAD left it.
	Ind31 bool `json:"ind31"`
}

// pageToken names a page of W1SFL: the positioning value of the load and the page.
type pageToken struct {
	Pos  string `json:"pos"`
	Page int    `json:"page"`
}

// ScreenHandler serves Nw490rScreen.
type ScreenHandler struct {
	nw490rv1.UnimplementedNw490RScreenServer
	svc        *application.Service
	cfg        screenstate.Config
	formats    map[string]screenstate.Format
	descriptor *nw490rv1.ScreenDescriptor
}

// NewScreenHandler builds the handler from the embedded descriptor (served unchanged).
func NewScreenHandler(svc *application.Service, cfg screenstate.Config, descriptorJSON []byte) (*ScreenHandler, error) {
	formats, err := screenstate.FormatsFromDescriptor(descriptorJSON)
	if err != nil {
		return nil, fmt.Errorf("nw490r: descriptor: %w", err)
	}
	desc := &nw490rv1.ScreenDescriptor{}
	if err := protojson.Unmarshal(descriptorJSON, desc); err != nil {
		return nil, fmt.Errorf("nw490r: descriptor: %w", err)
	}
	return &ScreenHandler{svc: svc, cfg: cfg, formats: formats, descriptor: desc}, nil
}

// DescribeScreen returns the descriptor as the platform derived it.
func (h *ScreenHandler) DescribeScreen(context.Context, *nw490rv1.Nw490RDescribeScreenRequest) (*nw490rv1.ScreenDescriptor, error) {
	return proto.Clone(h.descriptor).(*nw490rv1.ScreenDescriptor), nil
}

// W1ctl is the user's key on the control format W1CTL.
func (h *ScreenHandler) W1Ctl(ctx context.Context, req *nw490rv1.Nw490RW1CtlRequest) (*nw490rv1.Nw490RW1CtlResponse, error) {
	ctx, span := otel.Tracer("nw490r").Start(ctx, "screen.W1CTL")
	defer span.End()
	resp, err := h.w1ctl(ctx, req)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return resp, nil
}

func (h *ScreenHandler) w1ctl(ctx context.Context, req *nw490rv1.Nw490RW1CtlRequest) (*nw490rv1.Nw490RW1CtlResponse, error) {
	pkey, err := domain.ParsePkey(req.GetPkey())
	if err != nil {
		return nil, err
	}
	st, err := screenstate.Open[state](h.cfg, req.GetScreenState())
	if errors.Is(err, screenstate.ErrEmpty) {
		// The program starts: MOVE *BLANKS W1POS, EXSR LOAD, then the first EXFMT.
		// The request's key and fields are not looked at.
		st = state{}
		if err := h.load(ctx, &st, ""); err != nil {
			return nil, err
		}
		return h.ctlScreen(st, "")
	}
	if err != nil {
		return nil, domainerr.Wrap(domainerr.InvalidArgument, domain.CodeKeyInvalid+": screen_state is not valid", err)
	}
	if err := domain.CheckPos(req.GetW1Pos()); err != nil {
		return nil, err
	}
	dev, in, err := st.Dev.Receive(h.formats[formatCtl], req.GetKey().String(), map[string]string{"w1pos": req.GetW1Pos()})
	var refusal *screenstate.Refusal
	if errors.As(err, &refusal) {
		return nil, h.refuse(st, refusal)
	}
	if err != nil {
		return nil, fmt.Errorf("nw490r: display station: %w", err)
	}
	st.Dev = dev
	// C   12  GOTO DONE
	if cancel := req.GetKey() == nw490rv1.Nw490RKey_NW490R_KEY_CF12; cancel {
		return h.ctlReturn(st, pkey)
	}
	pos := in["w1pos"]
	// W1POS IFNE SVPOS: reload from the new position and show W1CTL again.
	if !domain.SamePos(pos, st.SvPos) {
		if err := h.load(ctx, &st, pos); err != nil {
			return nil, err
		}
		return h.ctlScreen(st, pos)
	}
	// READC W1SFL loop.
	changed := h.takeChanged(&st)
	newKey, selected, err := h.svc.Choose(pkey, changed)
	if err != nil {
		return nil, err
	}
	if selected {
		return h.ctlReturn(st, newKey)
	}
	return h.ctlScreen(st, pos) // GOTO AGAIN
}

// W1sfl is the user's key on the subfile rows, or a page request.
func (h *ScreenHandler) W1Sfl(ctx context.Context, req *nw490rv1.Nw490RW1SflRequest) (*nw490rv1.Nw490RW1SflResponse, error) {
	ctx, span := otel.Tracer("nw490r").Start(ctx, "screen.W1SFL")
	defer span.End()
	resp, err := h.w1sfl(ctx, req)
	if err != nil {
		return nil, svcruntime.StatusError(err)
	}
	return resp, nil
}

func (h *ScreenHandler) w1sfl(ctx context.Context, req *nw490rv1.Nw490RW1SflRequest) (*nw490rv1.Nw490RW1SflResponse, error) {
	pkey, err := domain.ParsePkey(req.GetPkey())
	if err != nil {
		return nil, err
	}
	st, err := screenstate.Open[state](h.cfg, req.GetScreenState())
	fresh := errors.Is(err, screenstate.ErrEmpty)
	if err != nil && !fresh {
		return nil, domainerr.Wrap(domainerr.InvalidArgument, domain.CodeKeyInvalid+": screen_state is not valid", err)
	}
	tok := pageToken{Pos: st.SvPos}
	if req.GetPageToken() != "" {
		tok, err = screenstate.Open[pageToken](h.cfg, req.GetPageToken())
		if err != nil {
			return nil, domainerr.Wrap(domainerr.InvalidArgument, domain.CodeKeyInvalid+": page_token is not valid", err)
		}
	}
	if tok.Page < 0 {
		return nil, domainerr.New(domainerr.InvalidArgument, domain.CodeKeyInvalid+": page_token is not valid")
	}
	loaded, err := h.svc.Load(ctx, tok.Pos)
	if err != nil {
		return nil, err
	}
	if fresh {
		// The program starts: LOAD ran, the first screen is shown; the request's key and
		// rows are not looked at.
		st = state{SvPos: tok.Pos, Ind31: loaded.SubfileDisplay}
		st.Dev = st.Dev.Wrote(formatSfl, nil).Wrote(formatCtl, map[string]string{"w1pos": tok.Pos})
	} else {
		pageRows := pageOf(loaded.Rows, tok.Page)
		cf12 := req.GetKey() == nw490rv1.Nw490RKey_NW490R_KEY_CF12
		written := make([]map[string]string, 0, len(req.GetRows()))
		sent := make([]map[string]string, 0, len(req.GetRows()))
		for _, r := range req.GetRows() {
			if len(r.GetW1Opt()) > 1 {
				return nil, domainerr.New(domainerr.InvalidArgument, domain.CodeOptionInvalid+": option must be at most 1 character")
			}
			row, ok := findRow(pageRows, r.GetW1Key())
			if !ok {
				return nil, domainerr.New(domainerr.InvalidArgument, domain.CodeRowNotOnPage+": row is not on the page named by page_token")
			}
			written = append(written, rowMap(row))
			sent = append(sent, map[string]string{"w1opt": r.GetW1Opt()})
		}
		dev, err := st.Dev.ReceiveRows(h.formats[formatSfl], req.GetKey().String(), written, sent)
		var refusal *screenstate.Refusal
		if errors.As(err, &refusal) {
			return nil, h.refuse(st, refusal)
		}
		if err != nil {
			return nil, fmt.Errorf("nw490r: display station: %w", err)
		}
		st.Dev = dev
		if cf12 { // C   12  GOTO DONE
			return h.sflReturn(st, pkey)
		}
		if len(req.GetRows()) > 0 {
			changed := h.takeChanged(&st)
			newKey, selected, err := h.svc.Choose(pkey, changed)
			if err != nil {
				return nil, err
			}
			if selected {
				return h.sflReturn(st, newKey)
			}
		}
	}
	page, msg := tok.Page, ""
	if last := lastPage(len(loaded.Rows)); page > last {
		page, msg = last, msgPastEnd
	}
	rows := pageOf(loaded.Rows, page)
	resp := &nw490rv1.Nw490RW1SflResponse{
		Status:    statusOK,
		Message:   msg,
		PageSize:  domain.PageSize,
		Next:      nextCtl, // the page is shown inside the control format
		EndOfList: page >= lastPage(len(loaded.Rows)),
	}
	for _, r := range rows {
		resp.Rows = append(resp.Rows, toWireRow(r))
	}
	if !resp.EndOfList {
		resp.NextPageToken, err = screenstate.Seal(h.cfg, pageToken{Pos: tok.Pos, Page: page + 1})
		if err != nil {
			return nil, fmt.Errorf("nw490r: page token: %w", err)
		}
	}
	resp.ScreenState, err = screenstate.Seal(h.cfg, st)
	if err != nil {
		return nil, fmt.Errorf("nw490r: screen state: %w", err)
	}
	return resp, nil
}

// load is EXSR LOAD for the screen: SETON 33, WRITE W1CTL (SFLCLR), the read, SVPOS.
func (h *ScreenHandler) load(ctx context.Context, st *state, pos string) error {
	loaded, err := h.svc.Load(ctx, pos)
	if err != nil {
		return err
	}
	st.SvPos = pos // MOVE W1POS SVPOS
	st.Ind31 = loaded.SubfileDisplay
	st.Dev = st.Dev.Wrote(formatSfl, nil) // SFLCLR drops the subfile's changed rows
	return nil
}

// takeChanged is the READC loop's source: the changed rows the display station holds.
func (h *ScreenHandler) takeChanged(st *state) []domain.Option {
	dev, rows := st.Dev.ChangedRows(formatSfl)
	st.Dev = dev
	out := make([]domain.Option, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.Option{Opt: r["w1opt"], Key: r["w1key"]})
	}
	return out
}

// ctlScreen is EXFMT W1CTL: the control format as written, with the first page's token.
func (h *ScreenHandler) ctlScreen(st state, pos string) (*nw490rv1.Nw490RW1CtlResponse, error) {
	st.Dev = st.Dev.Wrote(formatCtl, map[string]string{"w1pos": pos})
	sealed, err := screenstate.Seal(h.cfg, st)
	if err != nil {
		return nil, fmt.Errorf("nw490r: screen state: %w", err)
	}
	token, err := screenstate.Seal(h.cfg, pageToken{Pos: st.SvPos, Page: 0})
	if err != nil {
		return nil, fmt.Errorf("nw490r: page token: %w", err)
	}
	return &nw490rv1.Nw490RW1CtlResponse{
		Status:      statusOK,
		Next:        nextCtl,
		W1Pos:       pos,
		PageToken:   token,
		Ind_31:      st.Ind31, // SFLDSP
		Ind_32:      true,     // SFLDSPCTL
		Ind_33:      false,    // SFLCLR: set off again by LOAD
		Ind_34:      true,     // SFLEND
		ScreenState: sealed,
	}, nil
}

func (h *ScreenHandler) ctlReturn(st state, pkey cobolnum.Dec) (*nw490rv1.Nw490RW1CtlResponse, error) {
	out, err := pkeyOut(pkey)
	if err != nil {
		return nil, err
	}
	sealed, err := screenstate.Seal(h.cfg, st)
	if err != nil {
		return nil, fmt.Errorf("nw490r: screen state: %w", err)
	}
	return &nw490rv1.Nw490RW1CtlResponse{
		Status: statusOK, Next: nextRet, ReturnPkey: out, ScreenState: sealed,
		Ind_31: st.Ind31, Ind_32: true, Ind_34: true,
	}, nil
}

func (h *ScreenHandler) sflReturn(st state, pkey cobolnum.Dec) (*nw490rv1.Nw490RW1SflResponse, error) {
	out, err := pkeyOut(pkey)
	if err != nil {
		return nil, err
	}
	sealed, err := screenstate.Seal(h.cfg, st)
	if err != nil {
		return nil, fmt.Errorf("nw490r: screen state: %w", err)
	}
	return &nw490rv1.Nw490RW1SflResponse{
		Status: statusOK, Next: nextRet, ReturnPkey: out, ScreenState: sealed, PageSize: domain.PageSize,
	}, nil
}

// refuse answers a display station refusal with the state holding the refused input.
func (h *ScreenHandler) refuse(st state, r *screenstate.Refusal) error {
	st.Dev = r.Device
	sealed, err := screenstate.Seal(h.cfg, st)
	if err != nil {
		return fmt.Errorf("nw490r: screen state: %w", err)
	}
	return screengrpc.Refused(r, sealed)
}

func pkeyOut(d cobolnum.Dec) (int32, error) {
	v, err := strconv.ParseInt(d.Plain(), 10, 32)
	if err != nil {
		return 0, fmt.Errorf("nw490r: PKEY out: %w", err)
	}
	return int32(v), nil
}

func keyInt(d cobolnum.Dec) int64 {
	v, err := strconv.ParseInt(d.Plain(), 10, 64)
	if err != nil { // a 5,0 field always parses
		return 0
	}
	return v
}

func rowMap(r domain.ListRow) map[string]string {
	return map[string]string{"w1opt": " ", "w1key": strconv.FormatInt(keyInt(r.Key), 10), "w1name": r.Name}
}

func toWireRow(r domain.ListRow) *nw490rv1.Nw490RW1SflRow {
	return &nw490rv1.Nw490RW1SflRow{W1Opt: " ", W1Key: keyInt(r.Key), W1Name: r.Name}
}

func findRow(rows []domain.ListRow, key int64) (domain.ListRow, bool) {
	for _, r := range rows {
		if keyInt(r.Key) == key {
			return r, true
		}
	}
	return domain.ListRow{}, false
}

// lastPage is the index of the last page of n rows (0 for an empty list).
func lastPage(n int) int {
	if n == 0 {
		return 0
	}
	return (n - 1) / domain.PageSize
}

func pageOf(rows []domain.ListRow, page int) []domain.ListRow {
	from := page * domain.PageSize
	if from >= len(rows) {
		return nil
	}
	to := min(from+domain.PageSize, len(rows))
	return rows[from:to]
}
