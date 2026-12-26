// Package application is the NW200R program: the mainline, the subroutines and the
// 5250 screen sequence of Employee Master Maintenance. Every call to a screen rpc is
// one key press: it runs what the RPG does after the READ half of the EXFMT of that
// format, up to the next screen the program writes.
package application

import (
	"context"
	"errors"
	"strconv"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw200r/domain"
	"milton_prism/core/services/nw200r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/screenstate"
)

// PORT-NOTE: [The subfile page is re-read by position and offset, not held between calls] LODPAG's READs
// continue from the SETLL position of EMPMST1; a stateless service seals the position and the
// count of records already consumed, and reads that many again (Select.Limit = offset + 12,
// ORDER BY EMLNAM, EMFNAM, arrival). The page shown is the one loaded, kept in the sealed
// state like the subfile; a record added or deleted by another job between two pages can shift
// the next page by one, where the 5250 file cursor would not.
//
// PORT-NOTE: [Equal last and first names keep arrival order of the physical file] EMPMSTL1 has no
// UNIQUE and no FIFO/LIFO keyword, so equal keys read in arrival order; the read is
// ORDER BY EMLNAM, EMFNAM, RRN on EMPMST. Character order is the host's (EBCDIC), done by Db2.
//
// PORT-NOTE: [Edit codes and the header fields are the client's] S1EMP, D1EMP, D1BDAT and the like
// cross the wire as unedited integers; EDTCDE(Z) and EDTWRD('  /  /    ') are in the served
// descriptor for the client to apply. DATE, USER and TIME of the headers are not fields of the
// contract and are not produced here.
//
// PORT-NOTE: [FMT01 is written, never read] The program only WRITEs FMT01 (MSGLIN) before EXFMT
// SFLCTL: the message is returned as `message` and `msglin`, and a call to the Fmt01 rpc with a
// state is refused, since no key is ever read from it.
//
// PORT-NOTE: [Nw200r answers INTERACTIVE] NW200R has no *ENTRY parameters and no batch behaviour:
// its work is the Nw200rScreen rpcs, so the program rpc only reports that.
//
// PORT-NOTE: [Option 9 stops at the CALL for the client to run NW510R] The CALL 'NW510R' of TERR is
// returned as `call` with PEMP = WEMP; Resume continues PRCOPT with the remaining options.
//
// PORT-NOTE: [Indicators 50 to 58 persist across screens as in the RPG] Nothing resets them between
// subroutines (MOVSCR and CLRSCR do not), so a refused add leaves 51 on for a later change screen.
// They are kept in the sealed state, one named value each. Reproduced, not fixed.

// Service is the NW200R program over its files.
type Service struct {
	repo ports.Employees
	cfg  screenstate.Config
	fmts map[string]screenstate.Format
}

// NewService builds the program. descriptor is the embedded screen descriptor, from
// which the display station's facts (LC, VALUES) are taken.
func NewService(repo ports.Employees, cfg screenstate.Config, descriptor []byte) (*Service, error) {
	fm, err := screenstate.FormatsFromDescriptor(descriptor)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{FmtSflrec, FmtSflctl, FmtDtlrec, FmtDltrec, FmtNotrec} {
		if _, ok := fm[name]; !ok {
			return nil, errors.New("nw200r: the screen descriptor has no format " + name)
		}
	}
	return &Service{repo: repo, cfg: cfg, fmts: fm}, nil
}

// RefusedError is a read the display station refused (VALUES). Sealed is the
// screen_state to return with it.
type RefusedError struct {
	Refusal *screenstate.Refusal
	Sealed  string
}

func (e *RefusedError) Error() string { return e.Refusal.Error() }

// Result is what a screen rpc answers: the format shown next and its fields.
type Result struct {
	Next    string // FmtSflctl, FmtDtlrec, FmtDltrec, FmtNotrec or NextEnd; "" when Call is set
	Message string
	State   string
	Call    *Call
	Msglin  string
	Sfl     *SflctlView
	Dtl     *DtlView
	Dlt     *DltView
	Not     *NotView
}

// Call is the CALL 'NW510R' PARM WEMP the program stopped at.
type Call struct{ Pemp int32 }

// SflctlView is SFLCTL with the page of SFLREC it shows.
type SflctlView struct {
	C1Pos                      string
	PageToken                  string
	Rows                       []PageRow
	Ind31, Ind32, Ind33, Ind34 bool
}

// PageRow is one SFLREC row.
type PageRow struct {
	Emp              int64
	Lnam, Fnam, Titl string
}

// DtlView is DTLREC.
type DtlView struct {
	Mode                                                            string
	Emp, BDat, HDat, RptTo                                          int64
	Lnam, Fnam, Titl, Crts, Addr, City, Regn, Post, Cnty, Hphn, Ext string
	Rpnm, Msg                                                       string
	Ind40, Ind41, Ind51, Ind52, Ind53, Ind56, Ind57, Ind58          bool
}

// DltView is DLTREC.
type DltView struct {
	Emp  int64
	Name string
	Conf string
}

// NotView is NOTREC.
type NotView struct {
	Emp   int64
	Name  string
	Lines [domain.NoteLines]string
}

// Inputs of the screen rpcs.
type (
	// FmtIn is a call to FMT01, a format the program only writes.
	FmtIn struct{ State string }
	// SflctlIn is a key on SFLCTL.
	SflctlIn struct{ Key, C1Pos, State string }
	// SflrecIn is a key with the subfile rows: Rows[i] is the S1OPT of page row i. With no
	// rows and the Enter key it is a request to show the page of PageToken.
	SflrecIn struct {
		Key       string
		Rows      []string
		PageToken string
		State     string
	}
	// DtlIn is a key on DTLREC with its screen fields.
	DtlIn struct {
		Key                                                             string
		Emp, BDat, HDat, RptTo                                          int64
		Lnam, Fnam, Titl, Crts, Addr, City, Regn, Post, Cnty, Hphn, Ext string
		State                                                           string
	}
	// DltIn is a key on DLTREC.
	DltIn struct{ Key, Conf, State string }
	// NotIn is a key on NOTREC.
	NotIn struct {
		Key   string
		Lines [domain.NoteLines]string
		State string
	}
	// ResumeIn is the return of the called NW510R: PEMP as it handed it back.
	ResumeIn struct {
		State string
		Pemp  int32
	}
)

// PageOut is the answer of a subfile page request.
type PageOut struct {
	Rows      []PageRow
	PageToken string
}

// prog is one run of the program's code over a copy of its static storage.
type prog struct {
	ctx    context.Context
	svc    *Service
	st     state
	notice string
	call   *Call
	ended  bool
}

type pageToken struct {
	Rows  []pageRow `json:"rows"`
	Pos   string    `json:"pos"`
	Start int       `json:"start"`
}

func (s *Service) openState(sealed string) (state, bool, error) {
	st, err := screenstate.Open[state](s.cfg, sealed)
	switch {
	case errors.Is(err, screenstate.ErrEmpty):
		return state{}, true, nil
	case err != nil:
		return state{}, false, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid; send the one of the last response", err)
	}
	return st, false, nil
}

func (s *Service) newProg(ctx context.Context, st state) *prog {
	return &prog{ctx: ctx, svc: s, st: st}
}

// start is the program at its start: C1POS blank, EXSR NEWPOS, then MAIN's write of
// FMT01 and EXFMT SFLCTL.
func (p *prog) start() error {
	p.st = state{Dev: screenstate.Device{}, MsgLin: blank(78), D1Mode: blank(10), Nte: make([]string, domain.NoteLines)}
	if err := p.newpos(); err != nil {
		return err
	}
	return p.main()
}

func (s *Service) startResult(ctx context.Context) (*Result, error) {
	p := s.newProg(ctx, state{})
	if err := p.start(); err != nil {
		return nil, err
	}
	return p.result()
}

// Fmt01 is a call to FMT01: the program starts, or it is refused (the program never
// reads FMT01).
func (s *Service) Fmt01(ctx context.Context, in FmtIn) (*Result, error) {
	_, empty, err := s.openState(in.State)
	if err != nil {
		return nil, err
	}
	if !empty {
		return nil, domainerr.New(domainerr.FailedPrecondition, "FMT01 is only written by the program and is never read: call the rpc of the format named by next")
	}
	return s.startResult(ctx)
}

// Sflctl is a key on SFLCTL (the EXFMT of MAIN).
func (s *Service) Sflctl(ctx context.Context, in SflctlIn) (*Result, error) {
	st, empty, err := s.openState(in.State)
	if err != nil {
		return nil, err
	}
	if empty {
		return s.startResult(ctx)
	}
	if err := validKey(in.Key, true); err != nil {
		return nil, err
	}
	if len(in.C1Pos) > 20 {
		return nil, domainerr.New(domainerr.InvalidArgument, "c1pos is at most 20 characters")
	}
	p := s.newProg(ctx, st)
	if err := p.expect(FmtSflctl, resMain); err != nil {
		return nil, err
	}
	dev, got, err := p.st.Dev.Receive(s.fmts[FmtSflctl], in.Key, map[string]string{"c1pos": in.C1Pos})
	p.st.Dev = dev
	if err != nil {
		return nil, p.refusal(err)
	}
	if err := p.afterSflctl(in.Key, got["c1pos"]); err != nil {
		return nil, err
	}
	return p.result()
}

// Sflrec is a page request, or a key pressed with the rows of the page.
func (s *Service) Sflrec(ctx context.Context, in SflrecIn) (*Result, *PageOut, error) {
	st, empty, err := s.openState(in.State)
	if err != nil {
		return nil, nil, err
	}
	display := len(in.Rows) == 0 && (in.Key == "" || in.Key == KeyEnter)
	if empty {
		if display && in.PageToken != "" {
			out, err := s.pageOfToken(in.PageToken)
			return nil, out, err
		}
		res, err := s.startResult(ctx)
		return res, nil, err
	}
	if display {
		if in.PageToken != "" {
			out, err := s.pageOfToken(in.PageToken)
			return nil, out, err
		}
		pt, err := screenstate.Seal(s.cfg, pageToken{Rows: st.Page, Pos: st.Pos, Start: st.Start})
		if err != nil {
			return nil, nil, domainerr.Wrap(domainerr.Internal, "page token cannot be sealed", err)
		}
		rows, err := pageRows(st.Page)
		return nil, &PageOut{Rows: rows, PageToken: pt}, err
	}
	key := in.Key
	if key == "" {
		key = KeyEnter
	}
	if err := validKey(key, true); err != nil {
		return nil, nil, err
	}
	p := s.newProg(ctx, st)
	if err := p.expect(FmtSflctl, resMain); err != nil {
		return nil, nil, err
	}
	if len(in.Rows) > len(p.st.Page) {
		return nil, nil, domainerr.New(domainerr.InvalidArgument, "rows: at most the 12 rows of the page can be sent")
	}
	written := make([]map[string]string, len(in.Rows))
	sent := make([]map[string]string, len(in.Rows))
	for i, opt := range in.Rows {
		if len(opt) > 1 {
			return nil, nil, domainerr.New(domainerr.InvalidArgument, "s1opt is 1 character")
		}
		r := p.st.Page[i]
		written[i] = map[string]string{"s1opt": "", "s1emp": r.Emp, "s1lnam": r.Lnam, "s1fnam": r.Fnam, "s1titl": r.Titl}
		sent[i] = map[string]string{"s1opt": opt}
	}
	dev, err := p.st.Dev.ReceiveRows(s.fmts[FmtSflrec], key, written, sent)
	p.st.Dev = dev
	if err != nil {
		return nil, nil, p.refusal(err)
	}
	dev, got, err := p.st.Dev.Receive(s.fmts[FmtSflctl], key, map[string]string{})
	p.st.Dev = dev
	if err != nil {
		return nil, nil, p.refusal(err)
	}
	if err := p.afterSflctl(key, got["c1pos"]); err != nil {
		return nil, nil, err
	}
	res, err := p.result()
	return res, nil, err
}

func (s *Service) pageOfToken(tok string) (*PageOut, error) {
	pt, err := screenstate.Open[pageToken](s.cfg, tok)
	if err != nil {
		return nil, domainerr.Wrap(domainerr.InvalidArgument, "page_token is not valid", err)
	}
	rows, err := pageRows(pt.Rows)
	if err != nil {
		return nil, err
	}
	return &PageOut{Rows: rows, PageToken: tok}, nil
}

func pageRows(rows []pageRow) ([]PageRow, error) {
	out := make([]PageRow, 0, len(rows))
	for _, r := range rows {
		d, err := domain.Dec(domain.PicEmp, r.Emp)
		if err != nil {
			return nil, domainerr.Wrap(domainerr.InvalidArgument, "page_token is not valid", err)
		}
		n, err := domain.Int64(d)
		if err != nil {
			return nil, domainerr.Wrap(domainerr.InvalidArgument, "page_token is not valid", err)
		}
		out = append(out, PageRow{Emp: n, Lnam: r.Lnam, Fnam: r.Fnam, Titl: r.Titl})
	}
	return out, nil
}

func validKey(key string, subfile bool) error {
	switch key {
	case KeyEnter, KeyCF03, KeyCF12:
		return nil
	case KeyRollup, KeyCF06:
		if subfile {
			return nil
		}
	}
	return domainerr.New(domainerr.InvalidArgument, "key "+key+" is not a key of this format (Enter, CF03 and CF12 are)")
}

// expect checks the program is where the rpc says it is.
func (p *prog) expect(screen, resume string) error {
	if p.st.Screen != screen || p.st.Resume != resume {
		return domainerr.New(domainerr.FailedPrecondition, "the program is not waiting on this format: it shows "+p.st.Screen+"; call that format's rpc")
	}
	return nil
}

// refusal turns a display-station refusal into the error to answer, with the state
// sealed around the Device it carries.
func (p *prog) refusal(err error) error {
	var r *screenstate.Refusal
	if !errors.As(err, &r) {
		return domainerr.Wrap(domainerr.Internal, "display station failed", err)
	}
	st := p.st
	st.Dev = r.Device
	sealed, serr := screenstate.Seal(p.svc.cfg, st)
	if serr != nil {
		return domainerr.Wrap(domainerr.Internal, "screen_state cannot be sealed", serr)
	}
	return &RefusedError{Refusal: r, Sealed: sealed}
}

// ---- the mainline -----------------------------------------------------------------

// main is the MAIN tag: WRITE FMT01 and the write half of EXFMT SFLCTL.
func (p *prog) main() error {
	p.st.Screen, p.st.Resume = FmtSflctl, resMain
	p.st.Dev = p.st.Dev.Wrote(FmtSflctl, map[string]string{"c1pos": rtrim(p.st.C1Pos)})
	return nil
}

// afterSflctl is the code after EXFMT SFLCTL for the key and the C1POS read.
func (p *prog) afterSflctl(key, c1pos string) error {
	p.st.C1Pos = rtrim(c1pos)
	p.st.MsgLin = blank(78) // MOVE *BLANKS MSGLIN
	if key == KeyCF03 || key == KeyCF12 {
		p.ended = true // GOTO ENDPGM: SETON LR
		return nil
	}
	if key == KeyRollup { // indicator 25
		if p.st.Ind.SubfileEnd { // indicator 34
			var err error
			if p.st.MsgLin, err = movel(78, p.st.MsgLin, domain.Msg(7)); err != nil {
				return err
			}
		} else if err := p.lodpag(); err != nil {
			return err
		}
		return p.main()
	}
	if key == KeyCF06 {
		p.st.Ret = retAdd
		_, err := p.addEmp()
		return err
	}
	if rtrim(p.st.C1Pos) != rtrim(p.st.SvPos) {
		if err := p.newpos(); err != nil {
			return err
		}
		return p.main()
	}
	return p.prcopt()
}

// newpos is NEWPOS: SVPOS = C1POS, SETLL on EMPMST1, load a page.
func (p *prog) newpos() error {
	p.st.SvPos = p.st.C1Pos
	p.st.Pos = p.st.C1Pos
	p.st.Off = 0
	return p.lodpag()
}

// lodpag is LODPAG: clear the subfile and load up to 12 records.
func (p *prog) lodpag() error {
	p.st.Ind.SubfileClear = true              // SETON 33
	p.st.Dev = p.st.Dev.Wrote(FmtSflrec, nil) // WRITE SFLCTL (SFLCLR)
	p.st.Ind.SubfileDisplay = false           // SETOFF 31 33 34
	p.st.Ind.SubfileClear = false
	p.st.Ind.SubfileEnd = false
	rows, eof, err := p.svc.repo.Page(p.ctx, p.st.Pos, p.st.Off, domain.PageSize)
	if err != nil {
		return err
	}
	p.st.Start = p.st.Off
	p.st.Page = make([]pageRow, 0, len(rows))
	for _, r := range rows {
		p.st.Page = append(p.st.Page, pageRow{Emp: r.Emp.Plain(), Lnam: rtrim(r.Lnam), Fnam: rtrim(r.Fnam), Titl: rtrim(r.Titl)})
	}
	p.st.Off += len(rows)
	if eof { // *IN90 after the last READ: SETON 34
		p.st.Ind.SubfileEnd = true
	}
	p.st.Ind.SubfileDisplayCtl = true // SETON 32
	if len(rows) > 0 {                // RRN IFGT 0: SETON 31
		p.st.Ind.SubfileDisplay = true
		return nil
	}
	p.st.MsgLin, err = movel(78, p.st.MsgLin, domain.Msg(6))
	return err
}

// prcopt is PRCOPT: READC of the changed rows, one option each.
func (p *prog) prcopt() error {
	dev, rows := p.st.Dev.ChangedRows(FmtSflrec)
	p.st.Dev = dev
	p.st.Pending = nil
	for _, r := range rows {
		p.st.Pending = append(p.st.Pending, pend{Opt: r["s1opt"], Emp: r["s1emp"]})
	}
	p.st.Ret = retPrc
	return p.prcLoop()
}

func (p *prog) prcLoop() error {
	for len(p.st.Pending) > 0 {
		row := p.st.Pending[0]
		p.st.Pending = p.st.Pending[1:]
		p.st.Wemp = row.Emp // Z-ADD S1EMP WEMP
		if _, err := domain.Dec(domain.PicEmp, row.Emp); err != nil {
			return domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid", err)
		}
		susp, err := p.caseOpt(row.Opt)
		if err != nil {
			return err
		}
		if susp {
			return nil
		}
	}
	if err := p.newpos(); err != nil {
		return err
	}
	return p.main()
}

func (p *prog) caseOpt(opt string) (bool, error) {
	switch opt {
	case "2":
		return p.chgEmp()
	case "4":
		return p.dltEmp()
	case "5":
		return p.dspEmp()
	case "7":
		return p.notes()
	case "9":
		return p.terr()
	}
	return false, nil
}

// subDone is the return of a finished subroutine to its caller.
func (p *prog) subDone() error {
	if p.st.Ret == retAdd {
		if err := p.newpos(); err != nil { // C EXSR NEWPOS (indicator 06)
			return err
		}
		return p.main() // C GOTO MAIN
	}
	return p.prcLoop()
}

func (p *prog) wemp() (cobolnum.Dec, error) {
	d, err := domain.Dec(domain.PicEmp, p.st.Wemp)
	if err != nil {
		return d, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid", err)
	}
	return d, nil
}

func (p *prog) msglin(n int) error {
	var err error
	p.st.MsgLin, err = movel(78, p.st.MsgLin, domain.Msg(n))
	return err
}

// ---- result -----------------------------------------------------------------------

func (p *prog) result() (*Result, error) {
	res := &Result{}
	if p.ended {
		res.Next = NextEnd
		res.Message = ""
		return res, nil
	}
	sealed, err := screenstate.Seal(p.svc.cfg, p.st)
	if err != nil {
		return nil, domainerr.Wrap(domainerr.Internal, "screen_state cannot be sealed", err)
	}
	res.State = sealed
	if p.call != nil {
		res.Call = p.call
		return res, nil
	}
	res.Next = p.st.Screen
	switch p.st.Screen {
	case FmtSflctl:
		pt, err := screenstate.Seal(p.svc.cfg, pageToken{Rows: p.st.Page, Pos: p.st.Pos, Start: p.st.Start})
		if err != nil {
			return nil, domainerr.Wrap(domainerr.Internal, "page token cannot be sealed", err)
		}
		rows, err := pageRows(p.st.Page)
		if err != nil {
			return nil, err
		}
		i := p.st.Ind
		res.Message = rtrim(p.st.MsgLin)
		res.Msglin = res.Message
		res.Sfl = &SflctlView{C1Pos: rtrim(p.st.C1Pos), PageToken: pt, Rows: rows,
			Ind31: i.SubfileDisplay, Ind32: i.SubfileDisplayCtl, Ind33: i.SubfileClear, Ind34: i.SubfileEnd}
	case FmtDtlrec:
		v, err := p.dtlView()
		if err != nil {
			return nil, err
		}
		res.Dtl = v
		res.Message = p.notice
		if res.Message == "" {
			res.Message = v.Msg
		}
	case FmtDltrec:
		d, err := domain.Dec(domain.PicEmp, p.st.D2Emp)
		if err != nil {
			return nil, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid", err)
		}
		n, err := domain.Int64(d)
		if err != nil {
			return nil, err
		}
		res.Dlt = &DltView{Emp: n, Name: rtrim(p.st.D2Name), Conf: rtrim(p.st.D2Conf)}
		res.Message = p.notice
	case FmtNotrec:
		d, err := domain.Dec(domain.PicEmp, p.st.Wemp)
		if err != nil {
			return nil, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid", err)
		}
		n, err := domain.Int64(d)
		if err != nil {
			return nil, err
		}
		v := &NotView{Emp: n, Name: rtrim(p.st.N0Name)}
		for i := range v.Lines {
			if i < len(p.st.Nte) {
				v.Lines[i] = rtrim(p.st.Nte[i])
			}
		}
		res.Not = v
		res.Message = p.notice
	}
	return res, nil
}

func (p *prog) dtlView() (*DtlView, error) {
	d := p.st.D1
	v := &DtlView{Mode: rtrim(p.st.D1Mode), Lnam: d["d1lnam"], Fnam: d["d1fnam"], Titl: d["d1titl"], Crts: d["d1crts"],
		Addr: d["d1addr"], City: d["d1city"], Regn: d["d1regn"], Post: d["d1post"], Cnty: d["d1cnty"],
		Hphn: d["d1hphn"], Ext: d["d1ext"], Rpnm: d["d1rpnm"], Msg: rtrim(d["d1msg"])}
	for _, f := range []struct {
		key string
		pic cobolnum.Pic
		to  *int64
	}{{"d1emp", domain.PicEmp, &v.Emp}, {"d1bdat", domain.PicDate, &v.BDat}, {"d1hdat", domain.PicDate, &v.HDat}, {"d1rpto", domain.PicEmp, &v.RptTo}} {
		dec, err := domain.Dec(f.pic, d[f.key])
		if err != nil {
			return nil, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid", err)
		}
		if *f.to, err = domain.Int64(dec); err != nil {
			return nil, domainerr.Wrap(domainerr.Internal, "screen value is not numeric", err)
		}
	}
	i := p.st.Ind
	v.Ind40, v.Ind41 = i.KeyProtected, i.AllProtected
	v.Ind51, v.Ind52, v.Ind53 = i.EmpHighlight, i.LnamHighlight, i.FnamHighlight
	v.Ind56, v.Ind57, v.Ind58 = i.BirthHighlight, i.HireHighlight, i.RptoHighlight
	return v, nil
}

// Int64Str is the plain decimal text of a screen number.
func int64Str(n int64) string { return strconv.FormatInt(n, 10) }
