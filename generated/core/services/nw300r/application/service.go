package application

import (
	"context"
	"fmt"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw300r/domain"
	"milton_prism/core/services/nw300r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/screenstate"
)

// PORT-NOTE: [The subfile is read again for each page instead of being held between calls] The 5250 program loads up to 500 rows into SFLREC once; calls here are stateless, so LODSFL only checks that a first row exists and every page request or option run reads the file again from SVPOS (SETLL on the name) and takes the rows by position. Equivalent while no other job changes the file; a changed page is answered Aborted.
//
// PORT-NOTE: [Indicators 90, 91 and 92 are local outcomes of the file calls] They are the end-of-file and not-found results of READ, READC, READP and CHAIN and are tested only right after them, so each is a value in the function that makes the call; 33 is set and cleared inside LODSFL and is always off in the response. Indicators 50 to 57 are domain.Edit.
//
// PORT-NOTE: [The DATE, USER and TIME fields of NW300D are not part of the contract] They are system fields the display station fills; the rpcs carry no value for them.
//
// PORT-NOTE: [A WRITE of a supplier number already on file is AlreadyExists] unverified: the RPG WRITE has no error indicator, so the program would stop with a file exception; the port reports the duplicate to the caller and writes nothing.
//
// PORT-NOTE: [The CHECK result indicator 54 is on when a character is outside VALID] unverified: read from the RESULT_EQ site of the indicator list as "invalid character found"; the source never uses the POS result.
//
// PORT-NOTE: [CF03 pressed in a detail screen ends only that screen] The program tests 03 like 12 in CHGREC and ADDREC (GOTO CHGX, ADDX), so CF03 there returns to the list and does not end the program; on DLTREC, which tests only 12, CF03 acts as Enter.
//
// PORT-NOTE: [A message set while rows are processed is shown on the next SFLCTL, and a later MOVEL replaces it] MSGLIN is a state field; WRITE FMT01 shows it and the following MOVE *BLANKS clears it, as in the source. An empty list after a delete shows "No suppliers found", which LODSFL moves over the earlier message.
//
// Service is program NW300R.
type Service struct {
	repo    ports.SupplierRepository
	formats map[string]screenstate.Format
}

// NewService builds the program over the repository and the screen descriptor (the
// display station facts: VALUES and CHECK(LC) of each input field).
func NewService(repo ports.SupplierRepository, descriptor []byte) (*Service, error) {
	formats, err := screenstate.FormatsFromDescriptor(descriptor)
	if err != nil {
		return nil, err
	}
	return &Service{repo: repo, formats: formats}, nil
}

// Health is a cheap read of the file.
func (s *Service) Health(ctx context.Context) error { return s.repo.Ping(ctx) }

// Start is the program's first run: LODSFL with a blank C1POS, then MAIN shows FMT01
// and SFLCTL. It never looks at a request.
func (s *Service) Start(ctx context.Context) (Outcome, error) {
	return s.reload(ctx, &State{})
}

// lodsfl is subroutine LODSFL. The subfile contents are not kept: each page request reads
// the file again from SVPOS. It reports whether RRN > 0 (indicator 31).
func (s *Service) lodsfl(ctx context.Context, st *State) (bool, error) {
	st.Device = st.Device.Wrote(ScreenSflrec, nil) // SETON 33, WRITE SFLCTL: the subfile is cleared
	st.SvPos = st.C1pos
	first, err := s.repo.ListByName(ctx, st.C1pos, 1)
	if err != nil {
		return false, err
	}
	if len(first) == 0 {
		st.Msglin, err = domain.MovelMsg(st.Msglin, domain.MsgNoRows)
		return false, err
	}
	return true, nil
}

// reload is RELOAD: LODSFL, then MAIN.
func (s *Service) reload(ctx context.Context, st *State) (Outcome, error) {
	loaded, err := s.lodsfl(ctx, st)
	if err != nil {
		return Outcome{}, err
	}
	return s.main(st, loaded), nil
}

// main is MAIN: WRITE FMT01 shows MSGLIN, which is then blanked, and SFLCTL is written.
func (s *Service) main(st *State, loaded bool) Outcome {
	msg := st.Msglin
	st.Msglin = ""
	st.Screen = ScreenSflctl
	st.Rec, st.Origin, st.Mode = nil, "", ""
	st.Device = st.Device.Wrote(ScreenFmt01, map[string]string{"msglin": msg}).
		Wrote(ScreenSflctl, map[string]string{"c1pos": st.C1pos})
	return Outcome{State: *st, Next: ScreenSflctl, Message: msg, Sfl: &SflView{
		C1pos: st.C1pos, Pos: st.SvPos, Ind31: loaded, Ind32: true, Ind33: false, Ind34: true}}
}

func (s *Service) end() Outcome {
	return Outcome{Next: ScreenReturn} // CF03 or CF12: SETON LR, RETURN
}

func (s *Service) format(name string) (screenstate.Format, error) {
	f, ok := s.formats[name]
	if !ok {
		return screenstate.Format{}, fmt.Errorf("nw300r: format %s is not in the screen descriptor", name)
	}
	return f, nil
}

func wrongScreen(st State, want string) error {
	if st.Screen != want {
		return domain.Precondition(domain.CodeWrongScreen, "the program is not showing this screen")
	}
	return nil
}

// Sflctl is the user's key on SFLCTL with the value of C1POS.
func (s *Service) Sflctl(ctx context.Context, st State, key Key, c1pos string) (Outcome, error) {
	if err := wrongScreen(st, ScreenSflctl); err != nil {
		return Outcome{}, err
	}
	f, err := s.format(ScreenSflctl)
	if err != nil {
		return Outcome{}, err
	}
	dev, in, err := st.Device.Receive(f, string(key), map[string]string{"c1pos": c1pos})
	if err != nil {
		return Outcome{}, err
	}
	st.Device = dev
	return s.afterControl(ctx, &st, key, in["c1pos"])
}

// afterControl is the calculation that follows EXFMT SFLCTL.
func (s *Service) afterControl(ctx context.Context, st *State, key Key, c1pos string) (Outcome, error) {
	st.C1pos = c1pos
	switch key {
	case KeyCF03, KeyCF12: // 03 and 12: GOTO ENDPGM
		return s.end(), nil
	case KeyCF06: // 06: EXSR ADDREC, then GOTO RELOAD
		return s.addrec(ctx, st)
	}
	if !domain.SameKey(st.C1pos, st.SvPos) { // C1POS IFNE SVPOS: LODSFL, GOTO MAIN
		return s.reload(ctx, st)
	}
	dev, rows := st.Device.ChangedRows(ScreenSflrec) // PRCOPT: READC
	st.Device = dev
	st.Pending = st.Pending[:0]
	for _, r := range rows {
		st.Pending = append(st.Pending, Pending{Opt: r["s1opt"], Sup: r["s1sup"]})
	}
	st.Origin = originOpt
	return s.runLoop(ctx, st)
}

// runLoop is the READC loop of PRCOPT; it stops at the first screen it must show and
// continues with the next changed row when that screen is answered.
func (s *Service) runLoop(ctx context.Context, st *State) (Outcome, error) {
	for len(st.Pending) > 0 {
		row := st.Pending[0]
		st.Pending = st.Pending[1:]
		sup, err := domain.SupFromText(row.Sup)
		if err != nil {
			return Outcome{}, fmt.Errorf("nw300r: subfile row: %w", err)
		}
		st.Wsup = sup.Plain() // Z-ADD S1SUP WSUP
		var out *Outcome
		switch row.Opt { // S1OPT CASEQ '2', '4', '5'
		case "2":
			out, err = s.chgrec(ctx, st, sup)
		case "4":
			out, err = s.dltsup(ctx, st, sup)
		case "5":
			out, err = s.dsprec(ctx, st, sup)
		}
		if err != nil {
			return Outcome{}, err
		}
		if out != nil {
			return *out, nil
		}
	}
	return s.reload(ctx, st)
}

// afterDetail is what follows the end of CHGREC, ADDREC, DLTSUP or DSPREC.
func (s *Service) afterDetail(ctx context.Context, st *State) (Outcome, error) {
	st.Rec, st.Mode = nil, ""
	if st.Origin == originAdd { // GOTO RELOAD
		st.Origin = ""
		return s.reload(ctx, st)
	}
	return s.runLoop(ctx, st)
}

func dtlValues(mode string, r domain.Supplier) map[string]string {
	return map[string]string{
		"d1mode": mode, "smsup#": r.Sup.Plain(), "smname": r.Name, "smcont": r.Cont, "smtitl": r.Titl,
		"smaddr": r.Addr, "smcity": r.City, "smregn": r.Regn, "smpost": r.Post, "smcnty": r.Cnty,
		"smphon": r.Phon, "smfax": r.Fax, "smhome": r.Home,
	}
}

var errMessages = []struct {
	text string
	on   func(domain.Edit) bool
}{
	{"Company name required", func(e domain.Edit) bool { return e.Ind51 }},
	{"Country is required", func(e domain.Edit) bool { return e.Ind53 }},
	{"Phone has bad chars", func(e domain.Edit) bool { return e.Ind54 }},
	{"Fax has bad chars", func(e domain.Edit) bool { return e.Ind57 }},
}

// showDtl is EXFMT DTLREC: the format is written with the record buffer and indicators.
// With several ERRMSG indicators on, the first in screen order is the message.
func (s *Service) showDtl(st *State, rec domain.Supplier, ed domain.Edit, msg string) *Outcome {
	if msg == "" {
		for _, m := range errMessages {
			if m.on(ed) { // PORT-NOTE: [The first ERRMSG in screen order is shown] unverified: with two error indicators on, a 5250 shows one ERRMSG; the port picks the first field of the format.
				msg = m.text
				break
			}
		}
	}
	st.Device = st.Device.Wrote(ScreenDtlrec, dtlValues(st.Mode, rec))
	st.Screen = ScreenDtlrec
	return &Outcome{State: *st, Next: ScreenDtlrec, Message: msg, Dtl: &DtlView{
		Mode: st.Mode, Rec: rec, Ind40: st.Ind40, Ind41: st.Ind41,
		Ind51: ed.Ind51, Ind53: ed.Ind53, Ind54: ed.Ind54, Ind57: ed.Ind57}}
}

// chgrec is CHGREC up to its first EXFMT; nil when the record is not on file.
func (s *Service) chgrec(ctx context.Context, st *State, sup cobolnum.Dec) (*Outcome, error) {
	rec, found, err := s.repo.Get(ctx, sup)
	if err != nil {
		return nil, err
	}
	if !found { // indicator 92
		st.Msglin, err = domain.MovelMsg(st.Msglin, domain.MsgNotFound)
		return nil, err
	}
	img := imageOf(rec)
	st.Rec, st.Mode, st.Ind40, st.Ind41 = &img, modeChange, true, false
	return s.showDtl(st, rec, domain.Edit{}, ""), nil
}

// dsprec is DSPREC up to its EXFMT.
func (s *Service) dsprec(ctx context.Context, st *State, sup cobolnum.Dec) (*Outcome, error) {
	rec, found, err := s.repo.Get(ctx, sup)
	if err != nil {
		return nil, err
	}
	if !found {
		st.Msglin, err = domain.MovelMsg(st.Msglin, domain.MsgNotFound)
		return nil, err
	}
	img := imageOf(rec)
	st.Rec, st.Mode, st.Ind40, st.Ind41 = &img, modeDisplay, true, true
	return s.showDtl(st, rec, domain.Edit{}, ""), nil
}

// addrec is ADDREC up to its EXFMT: the next number is the last one plus one.
func (s *Service) addrec(ctx context.Context, st *State) (Outcome, error) {
	last, found, err := s.repo.Last(ctx) // SETGT *HIVAL, READP: indicator 90 is "not found"
	if err != nil {
		return Outcome{}, err
	}
	wsup, err := domain.NextSupplier(last, found)
	if err != nil {
		return Outcome{}, err
	}
	st.Wsup, st.Origin = wsup.Plain(), originAdd
	st.Rec, st.Mode, st.Ind40, st.Ind41 = nil, modeAdd, true, false
	return *s.showDtl(st, domain.Supplier{Sup: wsup}, domain.Edit{}, ""), nil // CLEAR SUPMSTR; Z-ADD WSUP SMSUP#
}

// dltsup is DLTSUP up to its EXFMT.
func (s *Service) dltsup(ctx context.Context, st *State, sup cobolnum.Dec) (*Outcome, error) {
	rec, found, err := s.repo.Get(ctx, sup)
	if err != nil {
		return nil, err
	}
	if !found {
		st.Msglin, err = domain.MovelMsg(st.Msglin, domain.MsgNotFound)
		return nil, err
	}
	img := imageOf(rec)
	st.Rec, st.Mode = &img, modeDelete
	return s.showDlt(st, rec, ""), nil
}

func (s *Service) showDlt(st *State, rec domain.Supplier, msg string) *Outcome {
	st.Device = st.Device.Wrote(ScreenDltrec, map[string]string{"d2sup": rec.Sup.Plain(), "d2name": rec.Name, "d2conf": "N"})
	st.Screen = ScreenDltrec
	return &Outcome{State: *st, Next: ScreenDltrec, Message: msg,
		Dlt: &DltView{Sup: rec.Sup.Plain(), Name: rec.Name, Conf: "N"}}
}

// Dtlrec is the user's key on DTLREC with the input fields.
func (s *Service) Dtlrec(ctx context.Context, st State, key Key, in DtlInput) (Outcome, error) {
	if err := wrongScreen(st, ScreenDtlrec); err != nil {
		return Outcome{}, err
	}
	if key == KeyCF06 {
		return Outcome{}, domain.Invalid(domain.CodeKeyNotAvailable, "CF06 is not available on this screen")
	}
	f, err := s.format(ScreenDtlrec)
	if err != nil {
		return Outcome{}, err
	}
	var sent map[string]string
	if st.Mode != modeDisplay { // DSPATR(PR) on 41: the fields cannot be typed into, the screen's values stand
		sent = map[string]string{"smname": in.Name, "smcont": in.Cont, "smtitl": in.Titl, "smaddr": in.Addr,
			"smcity": in.City, "smregn": in.Regn, "smpost": in.Post, "smcnty": in.Cnty,
			"smphon": in.Phon, "smfax": in.Fax, "smhome": in.Home}
	}
	dev, got, err := st.Device.Receive(f, string(key), sent)
	if err != nil {
		return Outcome{}, err
	}
	st.Device = dev
	if st.Mode == modeDisplay {
		return s.afterDetail(ctx, &st)
	}
	if key == KeyCF12 || key == KeyCF03 { // CHGX / ADDX
		return s.afterDetail(ctx, &st)
	}
	sup, err := domain.SupFromText(st.Wsup)
	if err != nil {
		return Outcome{}, err
	}
	buf := domain.Supplier{Sup: sup, Name: got["smname"], Cont: got["smcont"], Titl: got["smtitl"], Addr: got["smaddr"],
		City: got["smcity"], Regn: got["smregn"], Post: got["smpost"], Cnty: got["smcnty"],
		Phon: got["smphon"], Fax: got["smfax"], Home: got["smhome"]}
	var was domain.Supplier
	if st.Mode == modeChange {
		if st.Rec == nil {
			return Outcome{}, domain.Precondition(domain.CodeBadState, "the state holds no record")
		}
		if was, err = st.Rec.supplier(); err != nil {
			return Outcome{}, err
		}
		buf.Stat = was.Stat // the status is not on the screen: the CHAIN value stays
	}
	if ed := domain.EdtChk(buf); ed.Ind50 { // *IN50 CABEQ *ON: back to EXFMT
		return *s.showDtl(&st, buf, ed, ""), nil
	}
	if st.Mode == modeAdd {
		buf.Stat = "" // MOVE *BLANK SMSTAT
		if err := s.repo.Insert(ctx, buf); err != nil {
			return Outcome{}, err
		}
		st.Msglin, err = domain.MovelMsg(st.Msglin, domain.MsgAdded)
		if err != nil {
			return Outcome{}, err
		}
		return s.afterDetail(ctx, &st)
	}
	// PORT-NOTE: [UPDATE is guarded by the image the screen showed] The 5250 holds the record lock from CHAIN to UPDATE; a stateless call cannot, so the UPDATE matches the key and every column of the shown image, and a changed row is shown again with the conflict message. Declared deviation, tested.
	matched, err := s.repo.Update(ctx, was, buf)
	if err != nil {
		return Outcome{}, err
	}
	if !matched {
		return s.conflictDtl(ctx, &st, was.Sup)
	}
	st.Msglin, err = domain.MovelMsg(st.Msglin, domain.MsgChanged)
	if err != nil {
		return Outcome{}, err
	}
	return s.afterDetail(ctx, &st)
}

// conflictDtl re-reads the record another job changed and shows DTLREC again with it.
func (s *Service) conflictDtl(ctx context.Context, st *State, sup cobolnum.Dec) (Outcome, error) {
	cur, found, err := s.repo.Get(ctx, sup)
	if err != nil {
		return Outcome{}, err
	}
	if !found { // PORT-NOTE: [A record deleted by another job ends the detail screen with MSG(1)] The conflict message is longer than MSGLIN, so a vanished record reports the program's own "not found" message.
		st.Msglin, err = domain.MovelMsg(st.Msglin, domain.MsgNotFound)
		if err != nil {
			return Outcome{}, err
		}
		return s.afterDetail(ctx, st)
	}
	img := imageOf(cur)
	st.Rec = &img
	st.Wsup = cur.Sup.Plain()
	return *s.showDtl(st, cur, domain.Edit{}, screenstate.ConflictMessage), nil
}

// Dltrec is the user's key on DLTREC with D2CONF.
func (s *Service) Dltrec(ctx context.Context, st State, key Key, conf string) (Outcome, error) {
	if err := wrongScreen(st, ScreenDltrec); err != nil {
		return Outcome{}, err
	}
	if key == KeyCF06 {
		return Outcome{}, domain.Invalid(domain.CodeKeyNotAvailable, "CF06 is not available on this screen")
	}
	f, err := s.format(ScreenDltrec)
	if err != nil {
		return Outcome{}, err
	}
	dev, got, err := st.Device.Receive(f, string(key), map[string]string{"d2conf": conf})
	if err != nil {
		return Outcome{}, err
	}
	st.Device = dev
	if key == KeyCF12 { // 12: GOTO DLTX
		return s.afterDetail(ctx, &st)
	}
	if strings.TrimRight(got["d2conf"], " ") == "Y" {
		if st.Rec == nil {
			return Outcome{}, domain.Precondition(domain.CodeBadState, "the state holds no record")
		}
		was, err := st.Rec.supplier()
		if err != nil {
			return Outcome{}, err
		}
		// PORT-NOTE: [DELETE is guarded by the image the screen showed] Same optimistic scheme as UPDATE: a record changed or deleted since DLTREC was shown is not deleted.
		matched, err := s.repo.Delete(ctx, was)
		if err != nil {
			return Outcome{}, err
		}
		if !matched {
			cur, found, err := s.repo.Get(ctx, was.Sup)
			if err != nil {
				return Outcome{}, err
			}
			if found {
				img := imageOf(cur)
				st.Rec = &img
				return *s.showDlt(&st, cur, screenstate.ConflictMessage), nil
			}
			st.Msglin, err = domain.MovelMsg(st.Msglin, domain.MsgNotFound)
			if err != nil {
				return Outcome{}, err
			}
			return s.afterDetail(ctx, &st)
		}
		st.Msglin, err = domain.MovelMsg(st.Msglin, domain.MsgDeleted)
		if err != nil {
			return Outcome{}, err
		}
	}
	return s.afterDetail(ctx, &st)
}

// Page reads the subfile as LODSFL would load it (at most SFLSIZ rows from pos) and cuts
// the page at offset. An offset past the last row shows the last page with the system
// message for rolling past the end.
func (s *Service) Page(ctx context.Context, pos string, offset int) (Page, error) {
	all, err := s.repo.ListByName(ctx, pos, domain.SflSize)
	if err != nil {
		return Page{}, err
	}
	p := Page{}
	if offset < 0 || (offset > 0 && offset >= len(all)) {
		offset = 0
		if len(all) > 0 {
			offset = (len(all) - 1) / domain.SflPage * domain.SflPage
		}
		p.Message = "Roll up or down past the first or last record."
	}
	end := min(offset+domain.SflPage, len(all))
	p.Rows = all[offset:end]
	p.Offset = offset
	p.End = end >= len(all)
	if !p.End {
		p.NextOffset = end
	}
	return p, nil
}

// Sflrec is a key pressed with the subfile rows of the page the token names: opts[i] is
// S1OPT of row i of that page. With no rows and Enter it is a page request.
func (s *Service) Sflrec(ctx context.Context, st State, key Key, tok PageToken, opts []string) (Outcome, error) {
	if err := wrongScreen(st, ScreenSflctl); err != nil {
		return Outcome{}, err
	}
	page, err := s.Page(ctx, tok.Pos, tok.Offset)
	if err != nil {
		return Outcome{}, err
	}
	if len(opts) == 0 && key == KeyEnter {
		return Outcome{State: st, Next: ScreenSflctl, Message: page.Message, Page: &page}, nil
	}
	if len(opts) != len(page.Rows) {
		// the page was read again and is not the page the rows were typed on: the file changed
		return Outcome{}, domainerr.New(domainerr.Aborted, fmt.Sprintf("%s: the page now holds %d rows and %d were sent; request the page again", domain.CodeRowsMismatch, len(page.Rows), len(opts)))
	}
	written := make([]map[string]string, len(page.Rows))
	sent := make([]map[string]string, len(page.Rows))
	for i, e := range page.Rows {
		written[i] = map[string]string{"s1opt": " ", "s1sup": e.Sup.Plain(), "s1name": e.Name, "s1city": e.City, "s1cnty": e.Cnty}
		sent[i] = map[string]string{"s1opt": opts[i]}
	}
	rowsFmt, err := s.format(ScreenSflrec)
	if err != nil {
		return Outcome{}, err
	}
	dev, err := st.Device.ReceiveRows(rowsFmt, string(key), written, sent)
	if err != nil {
		return Outcome{}, err
	}
	st.Device = dev
	ctlFmt, err := s.format(ScreenSflctl)
	if err != nil {
		return Outcome{}, err
	}
	dev, in, err := st.Device.Receive(ctlFmt, string(key), nil)
	if err != nil {
		return Outcome{}, err
	}
	st.Device = dev
	c1pos, ok := in["c1pos"]
	if !ok {
		c1pos = st.C1pos
	}
	out, err := s.afterControl(ctx, &st, key, c1pos)
	if err != nil {
		return Outcome{}, err
	}
	if out.Next == ScreenSflctl && out.Sfl != nil {
		p, err := s.Page(ctx, out.Sfl.Pos, 0)
		if err != nil {
			return Outcome{}, err
		}
		out.Page = &p
	}
	return out, nil
}
