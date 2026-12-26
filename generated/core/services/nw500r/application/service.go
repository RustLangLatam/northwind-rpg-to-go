// Package application holds the NW500R program logic: the code table maintenance flow
// the RPG program runs between two screens.
package application

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw500r/domain"
	"milton_prism/core/services/nw500r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/screenstate"
)

// Service is the NW500R program.
type Service struct {
	repo ports.CodeRepository
}

// NewService builds the program over its file.
func NewService(repo ports.CodeRepository) *Service { return &Service{repo: repo} }

// HeadingsFor is the start of the RPG program: the title lookup (LOOKUP in TYP) and
// the extra fields the table type uses (indicators 61 and 62).
func HeadingsFor(ptype string) domain.Headings {
	h := domain.Headings{Ind61: true, Ind62: true, Title: "UNKNOWN"}
	switch strings.TrimRight(ptype, " ") {
	case "REG":
		h.Title = "Regions"
	case "SHP":
		h.Title = "Shippers"
	case "CAT":
		h.Title = "Product Categories"
	case "TER":
		h.Title = "Sales Territories"
	case "DEM":
		h.Title = "Customer Demographic Types"
	}
	h.Title = domain.Fit(domain.TitleLen, h.Title)
	h.Type = domain.Fit(domain.TypeLen, ptype)
	h.AltHead = domain.Fit(domain.AltHdLen, "")
	h.L1 = domain.Fit(domain.LabelLen, "")
	h.L2 = domain.Fit(domain.LabelLen, "")
	switch strings.TrimRight(ptype, " ") {
	case "SHP":
		h.Ind61 = false
		h.L1 = domain.Fit(domain.LabelLen, "Phone . . .")
		h.AltHead = domain.Fit(domain.AltHdLen, "Phone")
	case "CAT":
		h.Ind61 = false
		h.L1 = domain.Fit(domain.LabelLen, "Long desc .")
		h.AltHead = domain.Fit(domain.AltHdLen, "Long desc")
	case "TER":
		h.Ind62 = false
		h.L2 = domain.Fit(domain.LabelLen, "Region code")
		h.AltHead = domain.Fit(domain.AltHdLen, "Region")
	}
	return h
}

func span(ctx context.Context, name string) (context.Context, func(error)) {
	ctx, sp := otel.Tracer("nw500r/application").Start(ctx, name)
	return ctx, func(err error) {
		if err != nil {
			sp.SetStatus(codes.Error, "failed")
		}
		sp.End()
	}
}

// PORT-NOTE: [Option rows are applied in the order READC returns them] READC returns the changed
// subfile rows in relative record order; the display station facts (screenstate.Device) keep them in
// request order, which is the page order. Verified against the NW500R recordings in the Device docs
// (F6 with 4 typed and no Enter deletes the row after F12 on the add screen).

// PORT-NOTE: [The response indicators 51, 55, 56 and 58 are off on every read of DTLREC] The DDS
// ERRMSG(text ind) response indicator is turned off by the display station on the next input, so a
// message set before F12 does not come back on the next detail screen. Taken from the descriptor's
// ERRMSG facts; not replayed on the real IBM i (unverified).

// PORT-NOTE: [Several ERRMSG indicators on at once show the first in descriptor order] The message line
// holds one message; the port shows D1CODE's 55, 56, then D1DESC's 51, then D1ALT2's 58 (unverified).

// List is LODSFL: the records of the table type in key order, at most 200 (RRN CABEQ 200).
func (s *Service) List(ctx context.Context, ptype string) (domain.ListView, error) {
	recs, err := s.repo.ListByType(ctx, domain.Fit(domain.TypeLen, ptype), domain.ListMax)
	if err != nil {
		return domain.ListView{}, fmt.Errorf("list codes: %w", err)
	}
	v := domain.ListView{Headings: HeadingsFor(ptype)}
	for _, r := range recs {
		alt := r.Alt1
		if strings.TrimRight(ptype, " ") == "TER" {
			alt = r.Alt2
		}
		v.Rows = append(v.Rows, domain.Row{
			Opt:  domain.Fit(domain.OptLen, ""),
			Code: domain.Fit(domain.CodeLen, r.Code),
			Desc: domain.Fit(domain.S1DescLn, r.Desc),
			Alt:  domain.Fit(domain.S1AltLen, alt),
		})
	}
	return v, nil
}

// Status is the program-level call: it checks the table is readable and returns the table title.
func (s *Service) Status(ctx context.Context, ptype string) (string, error) {
	if err := domain.ValidatePtype(ptype); err != nil {
		return "", err
	}
	if _, err := s.List(ctx, ptype); err != nil {
		return "", err
	}
	return "OK", nil
}

// Start runs what the program does before its first EXFMT: initialisation and the subfile load.
func (s *Service) Start(ctx context.Context, ptype string) (domain.Screen, error) {
	if err := domain.ValidatePtype(ptype); err != nil {
		return domain.Screen{}, err
	}
	ctx, end := span(ctx, "nw500r.Start")
	scr, err := s.reload(ctx, domain.State{Ptype: ptype, Mode: domain.ModeList}, "")
	end(err)
	return scr, err
}

// reload is LODSFL followed by the write of FMT01: the list screen with the pending message line.
func (s *Service) reload(ctx context.Context, st domain.State, msglin string) (domain.Screen, error) {
	v, err := s.List(ctx, st.Ptype)
	if err != nil {
		return domain.Screen{}, err
	}
	if len(v.Rows) == 0 {
		msglin = domain.MsgNoCodes
	}
	st.Mode, st.Rows, st.Orig, st.D1, st.Msglin = domain.ModeList, nil, nil, domain.Detail{}, ""
	return domain.Screen{Next: domain.NextList, Msglin: msglin, List: &v, State: st}, nil
}

// ListKey is the key pressed on SFLCTL (EXFMT SFLCTL): rows are the READC rows the display
// station holds for the subfile.
func (s *Service) ListKey(ctx context.Context, st domain.State, key domain.Key, rows []domain.Option) (domain.Screen, error) {
	if st.Mode != domain.ModeList {
		return domain.Screen{}, domain.WrongScreen()
	}
	ctx, end := span(ctx, "nw500r.ListKey")
	scr, err := s.listKey(ctx, st, key, rows)
	end(err)
	return scr, err
}

func (s *Service) listKey(ctx context.Context, st domain.State, key domain.Key, rows []domain.Option) (domain.Screen, error) {
	switch key {
	case domain.KeyCF03, domain.KeyCF12: // GOTO ENDPGM; SETON LR
		// PORT-NOTE: [LR on ends the call with next=return] SETON LR ends the program, so the screen
		// call answers next=return and the caller gets PTYPE back unchanged (the program never changes it).
		return domain.Screen{Next: domain.NextReturn, State: st}, nil
	case domain.KeyCF06: // EXSR ADDREC, then PRCOPT
		st.Mode, st.Rows, st.Msglin = domain.ModeAdd, rows, ""
		st.D1 = blankDetail()
		return s.detail(st, false, false, false, false, ""), nil
	case domain.KeyEnter:
		st.Rows, st.Msglin = rows, ""
		return s.advance(ctx, st)
	}
	return domain.Screen{}, domain.InvalidArgument(domain.CodeInvalidKey, "Failure_Key_Not_Valid: the key is not one of Enter, CF03, CF06, CF12")
}

func blankDetail() domain.Detail {
	return domain.Detail{
		Code: domain.Fit(domain.CodeLen, ""), Desc: domain.Fit(domain.DescLen, ""),
		Alt1: domain.Fit(domain.Alt1Len, ""), Alt2: domain.Fit(domain.Alt2Len, ""),
	}
}

func detailOf(c domain.Code) domain.Detail {
	return domain.Detail{
		Code: domain.Fit(domain.CodeLen, c.Code), Desc: domain.Fit(domain.DescLen, c.Desc),
		Alt1: domain.Fit(domain.Alt1Len, c.Alt1), Alt2: domain.Fit(domain.Alt2Len, c.Alt2),
	}
}

// advance is PRCOPT from the next unprocessed row, then LODSFL. It stops at the next
// detail screen (CHGREC), saving the rows still to read in the state.
func (s *Service) advance(ctx context.Context, st domain.State) (domain.Screen, error) {
	st.Mode, st.Orig = domain.ModeList, nil
	for len(st.Rows) > 0 {
		r := st.Rows[0]
		st.Rows = st.Rows[1:]
		code := domain.Fit(domain.CodeLen, r.Code) // MOVEL S1CODE WCODE
		switch r.Opt {
		case "2":
			scr, shown, err := s.chgRec(ctx, &st, code)
			if err != nil || shown {
				return scr, err
			}
		case "4":
			if err := s.dltRec(ctx, &st, code); err != nil {
				return domain.Screen{}, err
			}
		}
	}
	return s.reload(ctx, st, st.Msglin)
}

// chgRec is CHGREC up to its EXFMT. shown is true when the detail screen is the result.
func (s *Service) chgRec(ctx context.Context, st *domain.State, code string) (domain.Screen, bool, error) {
	rec, found, err := s.repo.Get(ctx, domain.Fit(domain.TypeLen, st.Ptype), code)
	if err != nil {
		return domain.Screen{}, false, fmt.Errorf("change: read record: %w", err)
	}
	if !found {
		st.Msglin = domain.MsgNotFound
		return domain.Screen{}, false, nil
	}
	st.Mode, st.Orig, st.D1 = domain.ModeChange, &rec, detailOf(rec)
	return s.detail(*st, false, false, false, false, ""), true, nil
}

// dltRec is DLTREC: no confirmation and no where-used check.
func (s *Service) dltRec(ctx context.Context, st *domain.State, code string) error {
	typ := domain.Fit(domain.TypeLen, st.Ptype)
	_, found, err := s.repo.Get(ctx, typ, code)
	if err != nil {
		return fmt.Errorf("delete: read record: %w", err)
	}
	if !found {
		return nil
	}
	if _, err := s.repo.Delete(ctx, typ, code); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	st.Msglin = domain.MsgDeleted
	return nil
}

func (s *Service) detail(st domain.State, i51, i55, i56, i58 bool, message string) domain.Screen {
	mode := "CHANGE"
	if st.Mode == domain.ModeAdd {
		mode = "ADD"
	}
	return domain.Screen{
		Next:    domain.NextDetail,
		Message: message,
		Detail: &domain.DetailView{
			Headings: HeadingsFor(st.Ptype), Mode: domain.Fit(domain.ModeLen, mode), D1: st.D1,
			Ind51: i51, Ind55: i55, Ind56: i56, Ind58: i58,
		},
		State: st,
	}
}

// DetailKey is the key pressed on DTLREC (EXFMT DTLREC) of a change or an add. in holds
// the screen input as the display station delivers it (upper-cased without LC).
func (s *Service) DetailKey(ctx context.Context, st domain.State, key domain.Key, in domain.Detail) (domain.Screen, error) {
	if st.Mode != domain.ModeChange && st.Mode != domain.ModeAdd {
		return domain.Screen{}, domain.WrongScreen()
	}
	ctx, end := span(ctx, "nw500r.DetailKey")
	scr, err := s.detailKey(ctx, st, key, in)
	end(err)
	return scr, err
}

func (s *Service) detailKey(ctx context.Context, st domain.State, key domain.Key, in domain.Detail) (domain.Screen, error) {
	switch key {
	case domain.KeyCF03, domain.KeyCF12: // GOTO CHGX / ADDX: back to PRCOPT
		return s.advance(ctx, st)
	case domain.KeyEnter:
	default:
		return domain.Screen{}, domain.InvalidArgument(domain.CodeInvalidKey, "Failure_Key_Not_Valid: the detail screen answers Enter, CF03 and CF12")
	}
	h := HeadingsFor(st.Ptype)
	// The fields under DSPATR(PR) are not input: the program keeps the value it wrote.
	d := domain.Detail{
		Code: domain.Fit(domain.CodeLen, in.Code), Desc: domain.Fit(domain.DescLen, in.Desc),
		Alt1: domain.Fit(domain.Alt1Len, in.Alt1), Alt2: domain.Fit(domain.Alt2Len, in.Alt2),
	}
	if st.Mode == domain.ModeChange {
		d.Code = st.D1.Code // indicator 40
	}
	if h.Ind61 {
		d.Alt1 = st.D1.Alt1
	}
	if h.Ind62 {
		d.Alt2 = st.D1.Alt2
	}
	st.D1 = d
	if st.Mode == domain.ModeChange {
		return s.commitChange(ctx, st)
	}
	return s.commitAdd(ctx, st)
}

// edtChk is EDTCHK: the description is required, and a territory must point to a region.
func (s *Service) edtChk(ctx context.Context, st domain.State) (i50, i51, i58 bool, err error) {
	if domain.Blank(st.D1.Desc) {
		i50, i51 = true, true
	}
	if strings.TrimRight(st.Ptype, " ") == "TER" {
		_, found, err := s.repo.Get(ctx, domain.Fit(domain.TypeLen, "REG"), domain.Fit(domain.CodeLen, st.D1.Alt2))
		if err != nil {
			return false, false, false, fmt.Errorf("check region: %w", err)
		}
		if !found {
			i50, i58 = true, true
		}
	}
	return i50, i51, i58, nil
}

func (s *Service) commitChange(ctx context.Context, st domain.State) (domain.Screen, error) {
	if st.Orig == nil {
		return domain.Screen{}, domain.InvalidArgument(domain.CodeInvalidState, "Failure_State_Invalid: the screen state holds no record")
	}
	i50, i51, i58, err := s.edtChk(ctx, st)
	if err != nil {
		return domain.Screen{}, err
	}
	if i50 {
		return s.detail(st, i51, false, false, i58, ""), nil // GOTO CHG1
	}
	// PORT-NOTE: [Update is optimistic instead of holding the record lock across the screen] The RPG
	// CHAINs the record again (TPK04) and UPDATEs it; a stateless service cannot keep the lock the
	// 5250 held, so the UPDATE names the key and every column value the screen showed. When another
	// job changed the record meanwhile nothing is written, the record is read again and shown with
	// the conflict message. Deviation from the 5250, where the second job would wait for the lock.
	n, err := s.repo.UpdateIfUnchanged(ctx, *st.Orig, st.D1.Desc, st.D1.Alt1, st.D1.Alt2)
	if err != nil {
		return domain.Screen{}, fmt.Errorf("change: %w", err)
	}
	if n == 0 {
		cur, found, err := s.repo.Get(ctx, st.Orig.Type, st.Orig.Code)
		if err != nil {
			return domain.Screen{}, fmt.Errorf("change: read record again: %w", err)
		}
		if !found { // deleted meanwhile: back to the list as CHAIN not found does
			st.Msglin = domain.MsgNotFound
			return s.advance(ctx, st)
		}
		st.Orig, st.D1 = &cur, detailOf(cur)
		return s.detail(st, false, false, false, false, screenstate.ConflictMessage), nil
	}
	st.Msglin = domain.MsgChanged
	return s.advance(ctx, st)
}

func (s *Service) commitAdd(ctx context.Context, st domain.State) (domain.Screen, error) {
	if domain.Blank(st.D1.Code) {
		return s.detail(st, false, false, true, false, ""), nil // SETON 56, GOTO ADD1
	}
	typ := domain.Fit(domain.TypeLen, st.Ptype)
	code := domain.Fit(domain.CodeLen, st.D1.Code) // MOVEL D1CODE WCODE
	_, found, err := s.repo.Get(ctx, typ, code)
	if err != nil {
		return domain.Screen{}, fmt.Errorf("add: read record: %w", err)
	}
	if found {
		return s.detail(st, false, true, false, false, ""), nil // SETON 55
	}
	i50, i51, i58, err := s.edtChk(ctx, st)
	if err != nil {
		return domain.Screen{}, err
	}
	if i50 {
		return s.detail(st, i51, false, false, i58, ""), nil
	}
	err = s.repo.Insert(ctx, domain.Code{Type: typ, Code: code, Desc: st.D1.Desc, Alt1: st.D1.Alt1, Alt2: st.D1.Alt2})
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrExists) || domainerr.Is(err, domainerr.AlreadyExists):
		// PORT-NOTE: [A duplicate written between the check and the WRITE shows the exists error] The RPG
		// would fail on the WRITE (duplicate key); the port shows indicator 55 as for a code found by CHAIN.
		return s.detail(st, false, true, false, false, ""), nil
	default:
		return domain.Screen{}, fmt.Errorf("add: %w", err)
	}
	st.Msglin = domain.MsgAdded
	return s.advance(ctx, st)
}
