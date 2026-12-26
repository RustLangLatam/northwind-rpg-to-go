// Package application ports NW520R, the customer demographic types program: the
// subfile load (LODSFL), the option processing (PRCOPT) and the add dialog (ADDLNK),
// one key press per call.
package application

import (
	"context"
	"errors"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw520r/domain"
	"milton_prism/core/services/nw520r/ports"
	"milton_prism/pkg/rpgops"
	"milton_prism/pkg/screenstate"
)

// Service is the program.
type Service struct {
	customers ports.CustomerReader
	codes     ports.CodeTableReader
	demos     ports.DemographicStore
	formats   map[string]screenstate.Format
}

// NewService builds the program over its files and the display station's facts.
func NewService(c ports.CustomerReader, t ports.CodeTableReader, d ports.DemographicStore, formats map[string]screenstate.Format) *Service {
	return &Service{customers: c, codes: t, demos: d, formats: formats}
}

// PORT-GAP: [Stored text outside 7-bit ASCII cannot be moved into a fixed field] rpgops.Char
// holds single-byte ASCII only, so a CUSMST name or a CODTBL description with an accented
// letter fails the call (FailedPrecondition) where the RPG program moved the EBCDIC bytes
// unchanged. The 5250 would show the character.
//
// char is MOVEL of s into a fresh field of n characters (cut on the right, blank padded).
func char(n int, s string) (rpgops.Char, error) {
	c, err := rpgops.NewChar(n, s)
	if err != nil {
		return rpgops.Char{}, domain.ErrText(err)
	}
	return c, nil
}

// input is char for a request field: a value that does not fit is refused, never cut.
func input(field string, n int, s string) (rpgops.Char, error) {
	if len(s) > n {
		return rpgops.Char{}, domain.ErrInvalidField(field, n)
	}
	c, err := rpgops.NewChar(n, s)
	if err != nil {
		return rpgops.Char{}, domain.ErrInvalidField(field, n)
	}
	return c, nil
}

func keyName(k domain.Key) string {
	switch k {
	case domain.KeyCF03:
		return "CF03"
	case domain.KeyCF12:
		return "CF12"
	case domain.KeyCF06:
		return "CF06"
	}
	return "ENTER"
}

func customerKey(pcust string) (rpgops.Char, error) {
	if len(pcust) > domain.CustomerLen {
		return rpgops.Char{}, domain.ErrInvalidCustomer()
	}
	c, err := rpgops.NewChar(domain.CustomerLen, pcust)
	if err != nil {
		return rpgops.Char{}, domain.ErrInvalidCustomer()
	}
	return c, nil
}

// msglin is MOVEL MSG(i) MSGLIN: 50 characters into the 78-character field, the rest kept.
func msglin(cur rpgops.Char, i int) (rpgops.Char, error) {
	m, err := domain.Msg(i)
	if err != nil {
		return rpgops.Char{}, err
	}
	return rpgops.MovelCC(cur, m, false), nil
}

func blankMsglin() (rpgops.Char, error) { return char(domain.MsgLinLen, "") }

// Start is the program from *ENTRY to its first EXFMT SFLCTL: H1KEY and H1NAME from
// CUSMST, then LODSFL, then the write of FMT01.
func (s *Service) Start(ctx context.Context, pcust string) (Output, error) {
	cust, err := customerKey(pcust)
	if err != nil {
		return Output{}, err
	}
	name, found, err := s.customers.Name(ctx, cust.String())
	if err != nil {
		return Output{}, err
	}
	h1name, err := char(domain.NameLen, "")
	if err != nil {
		return Output{}, err
	}
	if found { // *IN92 off: MOVEL CMNAME H1NAME
		m, err := char(domain.NameLen, name)
		if err != nil {
			return Output{}, err
		}
		h1name = rpgops.MovelCC(h1name, m, false)
	} else { // MOVEL MSG(1) H1NAME
		m1, err := domain.Msg(1)
		if err != nil {
			return Output{}, err
		}
		h1name = rpgops.MovelCC(h1name, m1, false)
	}
	blank, err := char(domain.DescLen, "")
	if err != nil {
		return Output{}, err
	}
	st := State{Kind: KindState, PCust: cust.String(), H1Name: h1name.String(), Screen: domain.ScreenSflctl,
		LastDesc: blank.String(), Desc0: blank.String()}
	ml, err := blankMsglin()
	if err != nil {
		return Output{}, err
	}
	return s.reload(ctx, st, ml)
}

// CheckState refuses a call whose PCUST is not the customer the sealed state belongs to.
func (s *Service) CheckState(st State, pcust string) error {
	cust, err := customerKey(pcust)
	if err != nil {
		return err
	}
	if cust.String() != st.PCust {
		return domain.ErrStateMismatch()
	}
	return nil
}

type lookup struct {
	desc  string
	found bool
}

// loadSubfile is the READE loop of LODSFL: one SFLREC per CUSDEM record of the customer,
// with the description of its type from CODTBL. seed is S1DESC before the first row.
//
// PORT-NOTE: [S1DESC keeps the tail of the previous description on a not-on-file row] MOVEL
// '*NOT ON FILE' S1DESC has no P extender, so the 38 characters it does not reach keep what
// S1DESC held (the description of the row before, or of the last row of the previous load);
// qrpglesrc/nw520r.rpgle:72. Reproduced with rpgops.MovelCC and pad false; checked against
// the rpgops move rules, not replayed on an IBM i (unverified).
//
// PORT-NOTE: [The subfile holds at most SFLSIZ rows] the program writes every record read;
// the port stops at SFLSIZ(100) rows as the screen contract says. Whether the 5250 extends
// a subfile past SFLSIZ when the program keeps writing is not measured here (unverified).
func (s *Service) loadSubfile(ctx context.Context, cust, seed string) ([]domain.SubfileRow, string, cobolnum.Dec, error) {
	rrnPic, err := rpgops.NewPic(4, 0)
	if err != nil {
		return nil, "", cobolnum.Dec{}, err
	}
	zero, err := cobolnum.ParseNum("0")
	if err != nil {
		return nil, "", cobolnum.Dec{}, err
	}
	one, err := cobolnum.ParseNum("1")
	if err != nil {
		return nil, "", cobolnum.Dec{}, err
	}
	z, err := rpgops.ZAdd(rrnPic, zero, false) // Z-ADD 0 RRN
	if err != nil {
		return nil, "", cobolnum.Dec{}, err
	}
	rrn := z.Dec
	s1desc, err := char(domain.DescLen, seed)
	if err != nil {
		return nil, "", cobolnum.Dec{}, err
	}
	notOnFile, err := char(len(domain.NotOnFile), domain.NotOnFile)
	if err != nil {
		return nil, "", cobolnum.Dec{}, err
	}
	types, err := s.demos.List(ctx, cust, domain.SubfileSize)
	if err != nil {
		return nil, "", cobolnum.Dec{}, err
	}
	seen := map[string]lookup{} // one CHAIN per distinct code
	var rows []domain.SubfileRow
	for _, t := range types {
		r, err := rpgops.Add(rrnPic, rrn.Num(), one, false) // ADD 1 RRN
		if err != nil {
			return nil, "", cobolnum.Dec{}, err
		}
		rrn = r.Dec
		s1code, err := char(domain.CodeLen, t) // MOVEL CDTYPE S1CODE; WCODE the same
		if err != nil {
			return nil, "", cobolnum.Dec{}, err
		}
		l, ok := seen[s1code.String()]
		if !ok {
			d, found, err := s.codes.Description(ctx, domain.TypeDemographic, s1code.String())
			if err != nil {
				return nil, "", cobolnum.Dec{}, err
			}
			l = lookup{desc: d, found: found}
			seen[s1code.String()] = l
		}
		if !l.found { // *IN93 on
			s1desc = rpgops.MovelCC(s1desc, notOnFile, false)
		} else {
			d, err := char(60, l.desc) // CTDESC is 60A
			if err != nil {
				return nil, "", cobolnum.Dec{}, err
			}
			s1desc = rpgops.MovelCC(s1desc, d, false)
		}
		rows = append(rows, domain.SubfileRow{Opt: " ", Code: s1code.String(), Desc: s1desc.String()})
	}
	return rows, s1desc.String(), rrn, nil
}

// reload is LODSFL followed by the MAIN tag: the subfile is cleared and loaded, FMT01 is
// written with MSGLIN, MSGLIN is blanked and SFLCTL is shown.
func (s *Service) reload(ctx context.Context, st State, ml rpgops.Char) (Output, error) {
	_, last, rrn, err := s.loadSubfile(ctx, st.PCust, st.LastDesc)
	if err != nil {
		return Output{}, err
	}
	st.Desc0, st.LastDesc = st.LastDesc, last
	st.Device = st.Device.Wrote(domain.FormatSflrec, nil) // SFLCLR and the new load drop the changed rows
	zero, err := cobolnum.ParseNum("0")
	if err != nil {
		return Output{}, err
	}
	view := domain.SubfileView{H1Key: st.PCust, H1Name: st.H1Name,
		SubfileClear: false, SubfileDisplayControl: true, SubfileEnd: true} // 33 off, 32 and 34 on
	if rrn.Num().Cmp(zero) > 0 { // RRN IFGT 0: SETON 31
		view.SubfileDisplay = true
	} else { // MOVEL MSG(2) MSGLIN
		if ml, err = msglin(ml, 2); err != nil {
			return Output{}, err
		}
	}
	st.Screen = domain.ScreenSflctl
	st.Device = st.Device.
		Wrote(domain.FormatFmt01, map[string]string{"msglin": ml.String()}).
		Wrote(domain.FormatSflctl, map[string]string{"h1key": view.H1Key, "h1name": view.H1Name})
	return Output{State: st, Screen: domain.ScreenSflctl, Message: ml.Trimmed(), MsgLin: ml.String(), Sfl: view}, nil
}

// Page returns one page of the subfile as the control format shows it. An offset past the
// last row shows the last page with the system's paging message.
func (s *Service) Page(ctx context.Context, pcust, seed string, offset int) (domain.Page, error) {
	cust, err := customerKey(pcust)
	if err != nil {
		return domain.Page{}, err
	}
	rows, _, _, err := s.loadSubfile(ctx, cust.String(), seed)
	if err != nil {
		return domain.Page{}, err
	}
	var p domain.Page
	if offset < 0 {
		offset = 0
	}
	if offset >= len(rows) && len(rows) > 0 {
		offset = (len(rows) - 1) / domain.PageSize * domain.PageSize
		p.Message = domain.MsgRollPastEnd
	}
	end := min(offset+domain.PageSize, len(rows))
	p.Rows = rows[min(offset, len(rows)):end]
	p.End = end >= len(rows)
	p.NextOffset = end
	return p, nil
}

// PressSflctl is the program after EXFMT SFLCTL returns key, with the rows the user changed
// (empty when none): the exit keys, the add dialog, then PRCOPT and LODSFL.
func (s *Service) PressSflctl(ctx context.Context, st State, pcust string, key domain.Key, sent []domain.SubfileRow) (Output, error) {
	if err := s.CheckState(st, pcust); err != nil {
		return Output{}, err
	}
	if st.Screen != domain.ScreenSflctl {
		return Output{}, domain.ErrWrongScreen()
	}
	for _, r := range sent {
		if _, err := input("S1OPT", domain.OptLen, r.Opt); err != nil {
			return Output{}, err
		}
		if _, err := input("S1CODE", domain.CodeLen, r.Code); err != nil {
			return Output{}, err
		}
		if _, err := input("S1DESC", domain.DescLen, r.Desc); err != nil {
			return Output{}, err
		}
	}
	dev, _, err := st.Device.Receive(s.formats[domain.FormatSflctl], keyName(key), nil)
	if err != nil {
		return Output{}, err
	}
	st.Device = dev
	if len(sent) > 0 {
		if st.Device, err = s.receiveRows(ctx, st, key, sent); err != nil {
			return Output{}, err
		}
	}
	ml, err := blankMsglin()
	if err != nil {
		return Output{}, err
	}
	switch key {
	case domain.KeyCF03, domain.KeyCF12: // GOTO ENDPGM: SETON LR
		return Output{State: st, Screen: domain.ScreenReturn, ReturnPCust: st.PCust}, nil
	case domain.KeyCF06: // EXSR ADDLNK: the first EXFMT ADDREC
		blank, err := char(domain.CodeLen, "")
		if err != nil {
			return Output{}, err
		}
		st.Screen = domain.ScreenAddrec
		st.Device = st.Device.Wrote(domain.FormatAddrec, map[string]string{"a1code": blank.String()})
		return Output{State: st, Screen: domain.ScreenAddrec, Add: domain.AddView{A1Code: blank.String()}}, nil
	}
	return s.afterAdd(ctx, st, ml)
}

// receiveRows hands the display station the rows the request carries. written[i] is the
// row as the subfile last showed it, found by its code in a fresh read of the subfile;
// only S1OPT is taken from the request, S1CODE and S1DESC stay the server's.
func (s *Service) receiveRows(ctx context.Context, st State, key domain.Key, sent []domain.SubfileRow) (screenstate.Device, error) {
	list, _, _, err := s.loadSubfile(ctx, st.PCust, st.Desc0)
	if err != nil {
		return st.Device, err
	}
	written := make([]map[string]string, len(sent))
	sentMaps := make([]map[string]string, len(sent))
	for i, r := range sent {
		w := map[string]string{"s1opt": " ", "s1code": r.Code, "s1desc": r.Desc}
		for _, l := range list {
			// Equal under blank padding, as fixed-length fields are.
			if strings.TrimRight(l.Code, " ") == strings.TrimRight(r.Code, " ") {
				w = map[string]string{"s1opt": l.Opt, "s1code": l.Code, "s1desc": l.Desc}
				break
			}
		}
		written[i] = w
		sentMaps[i] = map[string]string{"s1opt": r.Opt}
	}
	return st.Device.ReceiveRows(s.formats[domain.FormatSflrec], keyName(key), written, sentMaps)
}

// afterAdd is what follows ADDLNK, or the Enter key itself: PRCOPT, then LODSFL, then MAIN.
func (s *Service) afterAdd(ctx context.Context, st State, ml rpgops.Char) (Output, error) {
	ml, err := s.prcopt(ctx, &st, ml)
	if err != nil {
		return Output{}, err
	}
	return s.reload(ctx, st, ml)
}

// prcopt is the READC loop: option 4 deletes the CUSDEM record of the row.
func (s *Service) prcopt(ctx context.Context, st *State, ml rpgops.Char) (rpgops.Char, error) {
	dev, changed := st.Device.ChangedRows(domain.FormatSflrec)
	st.Device = dev
	remove, err := char(domain.OptLen, domain.OptRemove)
	if err != nil {
		return ml, err
	}
	for _, row := range changed {
		opt, err := char(domain.OptLen, row["s1opt"])
		if err != nil {
			return ml, err
		}
		if !opt.Equal(remove) { // S1OPT IFEQ '4'
			continue
		}
		wcode, err := char(domain.CodeLen, row["s1code"]) // MOVE *BLANKS WCODE; MOVEL S1CODE WCODE
		if err != nil {
			return ml, err
		}
		// PORT-NOTE: [CHAIN and DELETE of a CUSDEM record run as one delete] the program
		// chains LNKKY2 and deletes when found (92 off); DELETE by the full key reports the
		// rows it removed, which is the same found test without a second round trip.
		removed, err := s.demos.Remove(ctx, st.PCust, wcode.String())
		if err != nil {
			return ml, err
		}
		if removed { // MOVEL MSG(3) MSGLIN
			if ml, err = msglin(ml, 3); err != nil {
				return ml, err
			}
		}
	}
	return ml, nil
}

// PressAddrec is the program after EXFMT ADDREC returns key. The display station turns the
// response indicators 51 and 52 of ERRMSG off on the next input, and the program sets them
// off again (SETOFF 5152), so none is kept between calls.
//
// PORT-NOTE: [ERRMSG indicators 51 and 52 do not survive the next input] the descriptor
// declares them as the response indicators the display station turns off on the next
// input; nothing is carried to the next ADDLNK. Taken from the descriptor, not replayed
// on an IBM i (unverified).
func (s *Service) PressAddrec(ctx context.Context, st State, pcust string, key domain.Key, a1code string) (Output, error) {
	if err := s.CheckState(st, pcust); err != nil {
		return Output{}, err
	}
	if st.Screen != domain.ScreenAddrec {
		return Output{}, domain.ErrWrongScreen()
	}
	if _, err := input("A1CODE", domain.CodeLen, a1code); err != nil {
		return Output{}, err
	}
	dev, in, err := st.Device.Receive(s.formats[domain.FormatAddrec], keyName(key), map[string]string{"a1code": a1code})
	if err != nil {
		return Output{}, err
	}
	st.Device = dev
	ml, err := blankMsglin()
	if err != nil {
		return Output{}, err
	}
	if key == domain.KeyCF12 || key == domain.KeyCF03 { // GOTO ADDX
		return s.afterAdd(ctx, st, ml)
	}
	// PORT-GAP: [A CF06 key on ADDREC is handled as Enter] the descriptor gives CF06 to
	// SFLCTL only, so the display station would not send it from ADDREC; the program
	// never tests it there, so it does what Enter does.
	wcode, err := char(domain.CodeLen, in["a1code"]) // MOVE *BLANKS WCODE; MOVEL A1CODE WCODE
	if err != nil {
		return Output{}, err
	}
	redisplay := func(codeNotFound, assigned bool, text string) (Output, error) {
		st.Device = st.Device.Wrote(domain.FormatAddrec, map[string]string{"a1code": wcode.String()})
		return Output{State: st, Screen: domain.ScreenAddrec, Message: text,
			Add: domain.AddView{A1Code: wcode.String(), CodeNotFound: codeNotFound, AlreadyAssigned: assigned}}, nil
	}
	_, found, err := s.codes.Description(ctx, domain.TypeDemographic, wcode.String()) // CTKEY CHAIN CODTBLR 93
	if err != nil {
		return Output{}, err
	}
	if !found { // SETON 51, GOTO ADD1
		return redisplay(true, false, domain.MsgCodeNotFound)
	}
	exists, err := s.demos.Exists(ctx, st.PCust, wcode.String()) // LNKKY2 CHAIN CUSDEMR 92
	if err != nil {
		return Output{}, err
	}
	if exists { // *IN92 IFEQ *OFF: SETON 52, GOTO ADD1
		return redisplay(false, true, domain.MsgAlreadyAssigned)
	}
	if err := s.demos.Add(ctx, st.PCust, wcode.String()); err != nil { // MOVEL PCUST CDCUST; MOVEL WCODE CDTYPE; WRITE CUSDEMR
		return Output{}, err
	}
	if ml, err = msglin(ml, 4); err != nil { // MOVEL MSG(4) MSGLIN
		return Output{}, err
	}
	return s.afterAdd(ctx, st, ml)
}

// IsRefusal reports whether err is a display-station refusal and returns it.
func IsRefusal(err error) (*screenstate.Refusal, bool) {
	var r *screenstate.Refusal
	if errors.As(err, &r) {
		return r, true
	}
	return nil, false
}
