// Package application is the NW100R program: the mainline, LODSFL, PRCOPT and the
// option subroutines, run one key press at a time. Each call opens the sealed
// screen_state, runs what the RPG program does after the key, up to the next screen
// (or CALL, or the end), and seals the state again.
package application

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"milton_prism/core/services/nw100r/domain"
	"milton_prism/core/services/nw100r/ports"
	"milton_prism/pkg/rpgops"
	"milton_prism/pkg/screenstate"
)

// Sub names the subroutine that is waiting for a screen.
const (
	subAdd = "ADD"
	subChg = "CHG"
	subDsp = "DSP"
	subDlt = "DLT"
	subOrd = "ORD"
	subTyp = "TYP"
)

// PORT-NOTE: [Each key press is one call; the RPG loop is kept in the sealed state] The RPG program
// loops on EXFMT; this service answers one key at a time, and what the program keeps in static
// fields between two screens (C1POS, SVPOS, MSGLIN, D1MODE, the indicators 40 to 57, the CUSMSTR
// buffer, the rows READC has still to return) is in the sealed screen_state. The behaviour is the
// program's; verified by the screen tests that walk each path through a gRPC connection.
// PORT-NOTE: [LR ends the program with next return] ENDPGM sets LR and returns (nw100r.rpgle:59);
// the response is next return with an empty screen_state, so the next call starts the program again.
// Service is the NW100R program.
type Service struct {
	repo    ports.CustomerRepository
	users   ports.UserSource
	clock   ports.Clock
	ss      screenstate.Config
	formats map[string]screenstate.Format
}

// New builds the program. descriptor is the embedded screen descriptor, from which the
// display station's facts (upper-casing, VALUES) are read.
func New(repo ports.CustomerRepository, users ports.UserSource, clock ports.Clock, ss screenstate.Config, descriptor []byte) (*Service, error) {
	formats, err := screenstate.FormatsFromDescriptor(descriptor)
	if err != nil {
		return nil, fmt.Errorf("nw100r: %w", err)
	}
	for _, name := range []string{"SFLREC", "SFLCTL", "FMT01", "DTLREC", "DLTREC"} {
		if _, ok := formats[name]; !ok {
			return nil, fmt.Errorf("nw100r: the screen descriptor has no format %s", name)
		}
	}
	return &Service{repo: repo, users: users, clock: clock, ss: ss, formats: formats}, nil
}

// Ping reads the store: the status of the program rpc and the readiness check.
func (s *Service) Ping(ctx context.Context) error { return s.repo.Ping(ctx) }

// RefusedError is a read the display station refused (VALUES). Sealed is the state to
// send back to the client with the refusal.
type RefusedError struct {
	Refusal *screenstate.Refusal
	Sealed  string
}

func (e *RefusedError) Error() string { return e.Refusal.Error() }

// optRow is a changed subfile row waiting for PRCOPT: S1CUST and S1OPT.
type optRow struct {
	Cust string `json:"c"`
	Opt  string `json:"o"`
}

// image is a CUSMSTR buffer in the sealed state.
type image struct {
	Cust string `json:"cu"`
	Name string `json:"na"`
	Cont string `json:"co"`
	Titl string `json:"ti"`
	Addr string `json:"ad"`
	City string `json:"ci"`
	Regn string `json:"re"`
	Post string `json:"po"`
	Cnty string `json:"cn"`
	Phon string `json:"ph"`
	Fax  string `json:"fx"`
	Stat string `json:"st"`
	CrDt string `json:"cr"`
	ChDt string `json:"ch"`
	ChUs string `json:"us"`
}

func toImage(c domain.Customer) *image {
	return &image{Cust: c.Cust, Name: c.Name, Cont: c.Cont, Titl: c.Titl, Addr: c.Addr, City: c.City,
		Regn: c.Regn, Post: c.Post, Cnty: c.Cnty, Phon: c.Phon, Fax: c.Fax, Stat: c.Stat,
		CrDt: c.CrDt.Plain(), ChDt: c.ChDt.Plain(), ChUs: c.ChUs}
}

func (i *image) customer() (domain.Customer, error) {
	if i == nil {
		return domain.Customer{}, domain.ErrInvalidScreenState()
	}
	cr, err := domain.ParseDate(i.CrDt)
	if err != nil {
		return domain.Customer{}, domain.ErrInvalidScreenState()
	}
	ch, err := domain.ParseDate(i.ChDt)
	if err != nil {
		return domain.Customer{}, domain.ErrInvalidScreenState()
	}
	return domain.Customer{Cust: i.Cust, Name: i.Name, Cont: i.Cont, Titl: i.Titl, Addr: i.Addr, City: i.City,
		Regn: i.Regn, Post: i.Post, Cnty: i.Cnty, Phon: i.Phon, Fax: i.Fax, Stat: i.Stat,
		CrDt: cr, ChDt: ch, ChUs: i.ChUs}, nil
}

// state is what the RPG program keeps in its static fields between two screens.
type state struct {
	At      string             `json:"at,omitempty"`  // the format waiting for a key, or CALL
	Sub     string             `json:"sub,omitempty"` // the subroutine that wrote it
	Dev     screenstate.Device `json:"dev"`
	C1Pos   string             `json:"c1pos,omitempty"`
	SvPos   string             `json:"svpos,omitempty"`
	Msglin  string             `json:"msg,omitempty"`
	Mode    string             `json:"mode,omitempty"` // D1MODE
	Ind     domain.Indicators  `json:"ind"`
	Rec     *image             `json:"rec,omitempty"` // the CUSMSTR buffer of the last CHAIN
	Pending []optRow           `json:"pend,omitempty"`
}

// pageToken names a page of the subfile as a screen loaded it.
type pageToken struct {
	Pos string `json:"p"`
	Off int    `json:"o"`
}

// session is one call: the opened state and the *LDA.
type session struct {
	s      *Service
	st     state
	lda    string
	msglin rpgops.Char
	mode   rpgops.Char
}

// begin opens the screen_state. started is true for the empty state: the program is
// starting and the call is not a key press.
func (s *Service) begin(stateText, lda string) (x *session, started bool, err error) {
	area, err := domain.PadLda(lda)
	if err != nil {
		return nil, false, err
	}
	x = &session{s: s, lda: area}
	st, err := screenstate.Open[state](s.ss, stateText)
	switch {
	case errors.Is(err, screenstate.ErrEmpty):
		started = true
	case err != nil:
		return nil, false, domain.ErrInvalidScreenState()
	default:
		x.st = st
	}
	if x.msglin, err = rpgops.NewChar(domain.LenMsglin, x.st.Msglin); err != nil {
		return nil, false, domain.ErrInvalidScreenState()
	}
	if x.mode, err = rpgops.NewChar(10, x.st.Mode); err != nil {
		return nil, false, domain.ErrInvalidScreenState()
	}
	return x, started, nil
}

func (x *session) sealState() (string, error) {
	x.st.Msglin = x.msglin.Trimmed()
	x.st.Mode = x.mode.Trimmed()
	sealed, err := screenstate.Seal(x.s.ss, x.st)
	if err != nil {
		return "", fmt.Errorf("nw100r: seal screen_state: %w", err)
	}
	return sealed, nil
}

// finish adds the *LDA and the sealed state to a screen output.
func (x *session) finish(out *Output) (*Output, error) {
	out.Lda = x.lda
	if out.Next == NextReturn {
		return out, nil
	}
	sealed, err := x.sealState()
	if err != nil {
		return nil, err
	}
	out.State = sealed
	return out, nil
}

// receive runs a key of format through the display station. A refusal is returned as a
// *RefusedError carrying the state to seal; the program does not run.
func (x *session) receive(format string, key Key, sent map[string]string) (map[string]string, error) {
	dev, in, err := x.st.Dev.Receive(x.s.formats[format], string(key), sent)
	if err != nil {
		return nil, x.refused(err)
	}
	x.st.Dev = dev
	return in, nil
}

func (x *session) refused(err error) error {
	var r *screenstate.Refusal
	if !errors.As(err, &r) {
		return fmt.Errorf("nw100r: display station: %w", err)
	}
	x.st.Dev = r.Device
	sealed, serr := x.sealState()
	if serr != nil {
		return serr
	}
	return &RefusedError{Refusal: r, Sealed: sealed}
}

func checkLen(field, v string, n int) error {
	if len([]rune(v)) > n {
		return domain.ErrFieldTooLong(field, n)
	}
	return nil
}

func rtrim(s string) string { return strings.TrimRight(s, " ") }

// ---- the mainline -------------------------------------------------------------

// start is the program's first call: LODSFL, WRITE FMT01 and the write half of EXFMT SFLCTL.
func (x *session) start(ctx context.Context) (*Output, error) {
	x.st = state{}
	x.msglin = domain.BlankMsglin()
	mode, err := rpgops.NewChar(10, "")
	if err != nil {
		return nil, err
	}
	x.mode = mode
	return x.reload(ctx)
}

// reload is the RELOAD tag: LODSFL, then MAIN.
func (x *session) reload(ctx context.Context) (*Output, error) {
	n, err := x.lodsfl(ctx)
	if err != nil {
		return nil, err
	}
	return x.showMain(n)
}

// PORT-GAP: [Subfile pages are read again from the file, not kept from the load] The 5250 keeps the
// 500 rows LODSFL wrote; a stateless service cannot, so each page request reads the file again from
// the position the page token holds. A customer added, renamed or deleted since the load shows (or
// disappears) in the page, where the original showed the rows as loaded. Rows the user typed an
// option on that are no longer in the page are still processed, by the customer number they carry.
// lodsfl is LODSFL: it clears the subfile, remembers C1POS in SVPOS and counts the rows the
// load would write (RRN). The rows themselves are read again for each page.
func (x *session) lodsfl(ctx context.Context) (int, error) {
	x.st.Dev = x.st.Dev.Wrote("SFLREC", nil)
	x.st.SvPos = x.st.C1Pos
	rows, err := x.s.repo.ListFrom(ctx, domain.Poskey(x.st.C1Pos), domain.SflSize)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		x.msglin = domain.MoveMsg(x.msglin, 6)
	}
	return len(rows), nil
}

// showMain is MAIN: WRITE FMT01 (MSGLIN as it stands), MOVE *BLANKS MSGLIN, and the write
// half of EXFMT SFLCTL.
func (x *session) showMain(rows int) (*Output, error) {
	shown := x.msglin
	x.st.Dev = x.st.Dev.Wrote("FMT01", map[string]string{"msglin": shown.String()})
	x.msglin = domain.BlankMsglin()
	x.st.Dev = x.st.Dev.Wrote("SFLCTL", map[string]string{"c1pos": x.st.C1Pos})
	x.st.At, x.st.Sub = NextSflctl, ""
	token, err := screenstate.Seal(x.s.ss, pageToken{Pos: x.st.SvPos})
	if err != nil {
		return nil, fmt.Errorf("nw100r: seal page token: %w", err)
	}
	return x.finish(&Output{
		Next:    NextSflctl,
		Message: shown.Trimmed(),
		Msglin:  shown.String(),
		Sflctl:  &SflctlScreen{C1Pos: x.st.C1Pos, PageToken: token, Ind31: rows > 0, Ind32: true, Ind33: false, Ind34: true},
	})
}

func (x *session) endpgm() (*Output, error) {
	return x.finish(&Output{Next: NextReturn})
}

// PORT-NOTE: [FMT01 has no input to read] The program only WRITEs FMT01, so a call with an empty
// state is the program starting, and a started program answers FailedPrecondition: its keys are
// read on SFLCTL (nw100r.rpgle:41).
// Fmt01 is a key on FMT01. The program only writes that format, so the call is the
// program's start; a started program has nothing to read there.
func (s *Service) Fmt01(ctx context.Context, in KeyIn) (*Output, error) {
	x, started, err := s.begin(in.State, in.Lda)
	if err != nil {
		return nil, err
	}
	if started {
		return x.start(ctx)
	}
	return nil, domain.ErrWrongScreen(x.st.At)
}

// Sflctl is a key on SFLCTL: the read half of EXFMT SFLCTL.
func (s *Service) Sflctl(ctx context.Context, in SflctlIn) (*Output, error) {
	x, started, err := s.begin(in.State, in.Lda)
	if err != nil {
		return nil, err
	}
	if started {
		return x.start(ctx)
	}
	if x.st.At != NextSflctl {
		return nil, domain.ErrWrongScreen(x.st.At)
	}
	if err := checkLen("c1pos", in.C1Pos, domain.LenPos); err != nil {
		return nil, err
	}
	vals, err := x.receive("SFLCTL", in.Key, map[string]string{"c1pos": in.C1Pos})
	if err != nil {
		return nil, err
	}
	return x.afterSflctl(ctx, in.Key, vals["c1pos"])
}

// afterSflctl is the mainline after EXFMT SFLCTL.
func (x *session) afterSflctl(ctx context.Context, key Key, c1pos string) (*Output, error) {
	x.st.C1Pos = rtrim(c1pos)
	switch key {
	case KeyCF03, KeyCF12:
		return x.endpgm()
	case KeyCF06:
		return x.addrec()
	}
	if !domain.SameText(x.st.C1Pos, x.st.SvPos) {
		return x.reload(ctx)
	}
	var rows []map[string]string
	x.st.Dev, rows = x.st.Dev.ChangedRows("SFLREC")
	x.st.Pending = x.st.Pending[:0]
	for _, r := range rows {
		x.st.Pending = append(x.st.Pending, optRow{Cust: r["s1cust"], Opt: r["s1opt"]})
	}
	return x.prcopt(ctx)
}

// ---- the subfile --------------------------------------------------------------

func sflrow(c domain.Customer) map[string]string {
	return map[string]string{"s1opt": "", "s1cust": c.Cust, "s1name": cut(c.Name, 30), "s1city": c.City, "s1cnty": c.Cnty}
}

// cut is MOVEL into a shorter field: the rightmost characters are lost.
func cut(s string, n int) string {
	r := []rune(rtrim(s))
	if len(r) > n {
		return rtrim(string(r[:n]))
	}
	return string(r)
}

func (s *Service) openToken(token string) (pageToken, error) {
	t, err := screenstate.Open[pageToken](s.ss, token)
	if err != nil || t.Off < 0 || t.Off >= domain.SflSize || len([]rune(t.Pos)) > domain.LenPos {
		return pageToken{}, domain.ErrInvalidPageToken()
	}
	return t, nil
}

// loadPage reads the page t names and whether the loaded subfile goes on after it.
func (s *Service) loadPage(ctx context.Context, t pageToken) (rows []domain.Customer, more bool, err error) {
	upto := min(domain.SflSize, t.Off+domain.SflPage+1)
	all, err := s.repo.ListFrom(ctx, domain.Poskey(t.Pos), upto)
	if err != nil {
		return nil, false, err
	}
	if t.Off >= len(all) {
		return nil, false, nil
	}
	end := min(t.Off+domain.SflPage, len(all))
	return all[t.Off:end], len(all) > end && end < domain.SflSize, nil
}

func pageRow(c domain.Customer) PageRow {
	r := sflrow(c)
	return PageRow{Opt: r["s1opt"], Cust: r["s1cust"], Name: r["s1name"], City: r["s1city"], Cnty: r["s1cnty"]}
}

// Sflrec shows a page (no rows, Enter) or is a key pressed with changed subfile rows.
func (s *Service) Sflrec(ctx context.Context, in SflrecIn) (*PageOut, *Output, error) {
	area, err := domain.PadLda(in.Lda)
	if err != nil {
		return nil, nil, err
	}
	if len(in.Rows) == 0 && in.Key == KeyEnter {
		t, err := s.openToken(in.PageToken)
		if err != nil {
			return nil, nil, err
		}
		return s.page(ctx, t, area)
	}
	x, started, err := s.begin(in.State, in.Lda)
	if err != nil {
		return nil, nil, err
	}
	if started {
		out, err := x.start(ctx)
		return nil, out, err
	}
	if x.st.At != NextSflctl {
		return nil, nil, domain.ErrWrongScreen(x.st.At)
	}
	var page []domain.Customer
	if len(in.Rows) > 0 {
		t, err := s.openToken(in.PageToken)
		if err != nil {
			return nil, nil, err
		}
		if page, _, err = s.loadPage(ctx, t); err != nil {
			return nil, nil, err
		}
	}
	written := make([]map[string]string, 0, len(in.Rows))
	sent := make([]map[string]string, 0, len(in.Rows))
	at := make([]int, 0, len(in.Rows))
	rowsOnPage := make([]map[string]string, 0, len(in.Rows))
	for i, r := range in.Rows {
		if err := checkLen("s1opt", r.Opt, 1); err != nil {
			return nil, nil, err
		}
		if domain.IsBlank(r.Cust) || len([]rune(r.Cust)) > domain.LenCust {
			return nil, nil, domain.ErrUnknownSubfileRow()
		}
		if k := indexOfCust(page, r.Cust); k >= 0 {
			at = append(at, k)
			rowsOnPage = append(rowsOnPage, sflrow(page[k]))
			continue
		}
		// The subfile the user typed on still held this row: the customer was changed or
		// deleted since. READC returns it all the same, and its CHAIN says what happened.
		at = append(at, len(page)+i)
		rowsOnPage = append(rowsOnPage, map[string]string{"s1opt": "", "s1cust": rtrim(r.Cust)})
	}
	// READC returns the rows in subfile order, whatever order the client sent them in.
	order := make([]int, len(in.Rows))
	for i := range order {
		order[i] = i
	}
	sortStable(order, func(a, b int) bool { return at[a] < at[b] })
	for _, k := range order {
		written = append(written, rowsOnPage[k])
		sent = append(sent, map[string]string{"s1opt": in.Rows[k].Opt})
	}
	dev, err := x.st.Dev.ReceiveRows(s.formats["SFLREC"], string(in.Key), written, sent)
	if err != nil {
		var r *screenstate.Refusal
		if !errors.As(err, &r) {
			return nil, nil, fmt.Errorf("nw100r: display station: %w", err)
		}
		return nil, nil, x.refused(err)
	}
	x.st.Dev = dev
	vals, err := x.receive("SFLCTL", in.Key, nil)
	if err != nil {
		return nil, nil, err
	}
	out, err := x.afterSflctl(ctx, in.Key, vals["c1pos"])
	return nil, out, err
}

func indexOfCust(page []domain.Customer, cust string) int {
	for i, c := range page {
		if domain.SameText(c.Cust, cust) {
			return i
		}
	}
	return -1
}

// sortStable is an insertion sort: the page holds 13 rows.
func sortStable(idx []int, less func(a, b int) bool) {
	for i := 1; i < len(idx); i++ {
		for j := i; j > 0 && less(idx[j], idx[j-1]); j-- {
			idx[j], idx[j-1] = idx[j-1], idx[j]
		}
	}
}

func (s *Service) page(ctx context.Context, t pageToken, lda string) (*PageOut, *Output, error) {
	rows, more, err := s.loadPage(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	po := &PageOut{Lda: lda, EndOfList: !more}
	for _, c := range rows {
		po.Rows = append(po.Rows, pageRow(c))
	}
	if more {
		next, err := screenstate.Seal(s.ss, pageToken{Pos: t.Pos, Off: t.Off + domain.SflPage})
		if err != nil {
			return nil, nil, fmt.Errorf("nw100r: seal page token: %w", err)
		}
		po.NextPageToken = next
	}
	return po, nil, nil
}

// ---- PRCOPT -------------------------------------------------------------------

// prcopt is PRCOPT: READC and CASEQ over the pending rows. It stops at the first screen or
// CALL an option raises; the rows still pending go on in the sealed state. With no row
// left it is the end of PRCOPT, and the mainline goes on at RELOAD.
func (x *session) prcopt(ctx context.Context) (*Output, error) {
	for len(x.st.Pending) > 0 {
		row := x.st.Pending[0]
		x.st.Pending = x.st.Pending[1:]
		var (
			out *Output
			err error
		)
		switch row.Opt {
		case "2":
			out, err = x.chgrec(ctx, row.Cust)
		case "4":
			out, err = x.dltcus(ctx, row.Cust)
		case "5":
			out, err = x.dsprec(ctx, row.Cust)
		case "8":
			out, err = x.ordrec(row.Cust)
		case "9":
			out, err = x.typrec(row.Cust)
		}
		if err != nil || out != nil {
			return out, err
		}
	}
	return x.reload(ctx)
}

// subDone is the end of an option subroutine: ADDREC goes on at RELOAD, the others return
// to the READC loop.
func (x *session) subDone(ctx context.Context) (*Output, error) {
	sub := x.st.Sub
	x.st.Sub, x.st.Rec = "", nil
	if sub == subAdd {
		return x.reload(ctx)
	}
	return x.prcopt(ctx)
}

// PORT-NOTE: [MOVEL into D1MODE keeps the characters it does not reach] MOVEL 'ADD' D1MODE has no P
// extender, so after 'CHANGE' the field is 'ADDNGE' and after 'DISPLAY' it is 'ADDPLAY'
// (nw100r.rpgle:122, 145, 205). The original does it, so the port does it, through rpgops.MovelCC;
// verified by TestMode_MovelKeepsTheRightOfTheOldValue against the rpgops MOVEL rule.
func (x *session) moveMode(lit string) error {
	f2, err := rpgops.NewChar(len(lit), lit)
	if err != nil {
		return err
	}
	x.mode = rpgops.MovelCC(x.mode, f2, false)
	return nil
}

// movscr is MOVSCR: the file record to the DTLREC fields.
func (x *session) movscr(c domain.Customer) (map[string]string, error) {
	pic := domain.DatePic()
	crdt, err := rpgops.ZAdd(pic, c.CrDt.Num(), false)
	if err != nil {
		return nil, err
	}
	chdt, err := rpgops.ZAdd(pic, c.ChDt.Num(), false)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"d1mode": x.mode.Trimmed(),
		"d1cust": c.Cust, "d1name": c.Name, "d1cont": c.Cont, "d1titl": c.Titl, "d1addr": c.Addr,
		"d1city": c.City, "d1regn": c.Regn, "d1post": c.Post, "d1cnty": c.Cnty, "d1phon": c.Phon, "d1fax": c.Fax,
		"d1crdt": crdt.Plain(), "d1chdt": chdt.Plain(), "d1chus": c.ChUs,
	}, nil
}

// clrscr is CLRSCR.
func (x *session) clrscr() map[string]string {
	return map[string]string{
		"d1mode": x.mode.Trimmed(),
		"d1cust": "", "d1name": "", "d1cont": "", "d1titl": "", "d1addr": "", "d1city": "",
		"d1regn": "", "d1post": "", "d1cnty": "", "d1phon": "", "d1fax": "",
		"d1crdt": "0", "d1chdt": "0", "d1chus": "",
	}
}

func atoi(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// showDtlrec is the write half of EXFMT DTLREC. msg overrides the ERRMSG text of the
// error indicators (the optimistic-write conflict message).
func (x *session) showDtlrec(vals map[string]string, msg string) (*Output, error) {
	x.st.Dev = x.st.Dev.Wrote("DTLREC", vals)
	x.st.At = NextDtlrec
	if msg == "" {
		msg = x.st.Ind.ErrMsg()
	}
	i := x.st.Ind
	return x.finish(&Output{Next: NextDtlrec, Message: msg, Dtlrec: &DtlrecScreen{
		Mode: vals["d1mode"], Cust: rtrim(vals["d1cust"]), Name: rtrim(vals["d1name"]), Cont: rtrim(vals["d1cont"]),
		Titl: rtrim(vals["d1titl"]), Addr: rtrim(vals["d1addr"]), City: rtrim(vals["d1city"]), Regn: rtrim(vals["d1regn"]),
		Post: rtrim(vals["d1post"]), Cnty: rtrim(vals["d1cnty"]), Phon: rtrim(vals["d1phon"]), Fax: rtrim(vals["d1fax"]),
		CrDt: atoi(vals["d1crdt"]), ChDt: atoi(vals["d1chdt"]), ChUs: rtrim(vals["d1chus"]),
		Ind40: i.Protectkey, Ind41: i.Protectall, Ind51: i.NameReq, Ind53: i.CntyReq, Ind54: i.PhonBad,
		Ind55: i.CustExists, Ind56: i.CustReq, Ind57: i.FaxBad,
	}})
}

func (x *session) showDltrec(c domain.Customer, msg string) (*Output, error) {
	vals := map[string]string{"d2cust": c.Cust, "d2name": c.Name, "d2conf": "N"}
	x.st.Dev = x.st.Dev.Wrote("DLTREC", vals)
	x.st.At = NextDltrec
	return x.finish(&Output{Next: NextDltrec, Message: msg, Dltrec: &DltrecScreen{Cust: rtrim(c.Cust), Name: rtrim(c.Name), Conf: "N"}})
}

// ---- CHGREC, DSPREC, ADDREC, DLTCUS -------------------------------------------

func (x *session) chgrec(ctx context.Context, cust string) (*Output, error) {
	c, found, err := x.s.repo.Get(ctx, cust)
	if err != nil {
		return nil, err
	}
	if !found {
		x.msglin = domain.MoveMsg(x.msglin, 1)
		return nil, nil
	}
	return x.showChange(c, "")
}

func (x *session) showChange(c domain.Customer, msg string) (*Output, error) {
	if err := x.moveMode("CHANGE"); err != nil {
		return nil, err
	}
	x.st.Ind.Protectkey, x.st.Ind.Protectall = true, false
	vals, err := x.movscr(c)
	if err != nil {
		return nil, err
	}
	x.st.Rec, x.st.Sub = toImage(c), subChg
	return x.showDtlrec(vals, msg)
}

func (x *session) dsprec(ctx context.Context, cust string) (*Output, error) {
	c, found, err := x.s.repo.Get(ctx, cust)
	if err != nil {
		return nil, err
	}
	if !found {
		x.msglin = domain.MoveMsg(x.msglin, 1)
		return nil, nil
	}
	if err := x.moveMode("DISPLAY"); err != nil {
		return nil, err
	}
	x.st.Ind.Protectkey, x.st.Ind.Protectall = true, true
	vals, err := x.movscr(c)
	if err != nil {
		return nil, err
	}
	x.st.Sub = subDsp
	return x.showDtlrec(vals, "")
}

func (x *session) addrec() (*Output, error) {
	if err := x.moveMode("ADD"); err != nil {
		return nil, err
	}
	x.st.Ind.Protectkey, x.st.Ind.Protectall = false, false
	x.st.Sub = subAdd
	return x.showDtlrec(x.clrscr(), "")
}

func (x *session) dltcus(ctx context.Context, cust string) (*Output, error) {
	c, found, err := x.s.repo.Get(ctx, cust)
	if err != nil {
		return nil, err
	}
	if !found {
		x.msglin = domain.MoveMsg(x.msglin, 1)
		return nil, nil
	}
	x.st.Rec, x.st.Sub = toImage(c), subDlt
	return x.showDltrec(c, "")
}

// PORT-NOTE: [The local data area travels in the request and the response] OUT LDA writes the job's
// *LDA; here the area is the lda field the client sends and the return_lda it gets back, and NW610R
// (called by the client, as the contract says) reads it from there. After the CALL, Resume takes the
// area NW610R left (returned.nw610r.lda) as the new lda.
// ordrec is ORDREC: MOVEL S1CUST LDCUST, OUT LDA, CALL 'NW610R'.
func (x *session) ordrec(cust string) (*Output, error) {
	lda, err := domain.LdaWithCust(x.lda, cust)
	if err != nil {
		return nil, err
	}
	x.lda = lda
	x.st.At, x.st.Sub = "CALL", subOrd
	return x.finish(&Output{Call: &Call{Program: ProgramNW610R, Lda: lda}})
}

// typrec is TYPREC: CALL 'NW520R' PARM S1CUST.
func (x *session) typrec(cust string) (*Output, error) {
	x.st.At, x.st.Sub = "CALL", subTyp
	return x.finish(&Output{Call: &Call{Program: ProgramNW520R, Pcust: rtrim(cust)}})
}

// Resume goes on after the CALL the sealed state stopped at.
func (s *Service) Resume(ctx context.Context, in ResumeIn) (*Output, error) {
	x, started, err := s.begin(in.State, in.Lda)
	if err != nil {
		return nil, err
	}
	if started {
		return nil, domain.ErrInvalidScreenState()
	}
	if x.st.At != "CALL" {
		return nil, domain.ErrWrongScreen(x.st.At)
	}
	if r := in.Returned; r != nil {
		switch {
		case x.st.Sub == subOrd && r.Program == ProgramNW610R:
			if r.Lda != "" {
				if x.lda, err = domain.PadLda(r.Lda); err != nil {
					return nil, err
				}
			}
		case x.st.Sub == subTyp && r.Program == ProgramNW520R:
			// PARM S1CUST hands PCUST back into S1CUST; the next READC overwrites it.
			if err := checkLen("pcust", r.Pcust, domain.LenCust); err != nil {
				return nil, err
			}
		default:
			return nil, domain.ErrInvalidCallReturn()
		}
	}
	return x.subDone(ctx)
}

// ---- the DTLREC and DLTREC reads ---------------------------------------------

var dtlrecWidths = []struct {
	name string
	n    int
}{
	{"d1cust", domain.LenCust}, {"d1name", domain.LenName}, {"d1cont", domain.LenCont}, {"d1titl", domain.LenTitl},
	{"d1addr", domain.LenAddr}, {"d1city", domain.LenCity}, {"d1regn", domain.LenRegn}, {"d1post", domain.LenPost},
	{"d1cnty", domain.LenCnty}, {"d1phon", domain.LenPhon}, {"d1fax", domain.LenFax},
}

// Dtlrec is a key on DTLREC, in the mode the sealed state holds.
func (s *Service) Dtlrec(ctx context.Context, in KeyIn) (*Output, error) {
	x, started, err := s.begin(in.State, in.Lda)
	if err != nil {
		return nil, err
	}
	if started {
		return x.start(ctx)
	}
	if x.st.At != NextDtlrec {
		return nil, domain.ErrWrongScreen(x.st.At)
	}
	sent := map[string]string{}
	for _, f := range dtlrecWidths {
		// DSPATR(PR): the field was shown protected, so what the request holds is ignored.
		if x.st.Ind.Protectall || (f.name == "d1cust" && x.st.Ind.Protectkey) {
			continue
		}
		v := in.Fields[f.name]
		if err := checkLen(f.name, v, f.n); err != nil {
			return nil, err
		}
		sent[f.name] = v
	}
	vals, err := x.receive("DTLREC", in.Key, sent)
	if err != nil {
		return nil, err
	}
	switch x.st.Sub {
	case subChg:
		return x.chgKey(ctx, in.Key, vals)
	case subAdd:
		return x.addKey(ctx, in.Key, vals)
	default: // DSPREC reads the format and returns, whatever the key
		return x.subDone(ctx)
	}
}

// PORT-NOTE: [UPDATE of a record read earlier is optimistic, with no lock held across the screen] The
// original holds the CHAIN lock of CUSMST while the screen is up (a second job waits). A stateless
// call cannot, so the UPDATE runs where the key and every column value the screen showed still match;
// if another job changed or deleted the record, nothing is written and the same format is shown again
// with the current record and screenstate.ConflictMessage. A declared deviation from the 5250.
func (x *session) chgKey(ctx context.Context, key Key, vals map[string]string) (*Output, error) {
	if key == KeyCF12 || key == KeyCF03 {
		return x.subDone(ctx)
	}
	x.st.Ind.EdtChk(vals["d1name"], vals["d1cnty"], vals["d1phon"], vals["d1fax"])
	if x.st.Ind.Error {
		return x.showDtlrec(vals, "")
	}
	read, err := x.st.Rec.customer()
	if err != nil {
		return nil, err
	}
	next := read
	moveFil(&next, vals)
	if next.ChDt, err = domain.Udate(x.s.clock.Now()); err != nil {
		return nil, err
	}
	next.ChUs = x.s.users.JobUser(ctx)
	ok, err := x.s.repo.UpdateIfUnchanged(ctx, read, next)
	if err != nil {
		return nil, err
	}
	if !ok {
		cur, found, err := x.s.repo.Get(ctx, read.Cust)
		if err != nil {
			return nil, err
		}
		if !found {
			x.msglin = domain.MoveMsg(x.msglin, 1)
			return x.subDone(ctx)
		}
		return x.showChange(cur, screenstate.ConflictMessage)
	}
	x.msglin = domain.MoveMsg(x.msglin, 2)
	return x.subDone(ctx)
}

// moveFil is MOVFIL: the screen fields to the record, all of equal length.
func moveFil(c *domain.Customer, v map[string]string) {
	c.Name, c.Cont, c.Titl, c.Addr = rtrim(v["d1name"]), rtrim(v["d1cont"]), rtrim(v["d1titl"]), rtrim(v["d1addr"])
	c.City, c.Regn, c.Post, c.Cnty = rtrim(v["d1city"]), rtrim(v["d1regn"]), rtrim(v["d1post"]), rtrim(v["d1cnty"])
	c.Phon, c.Fax = rtrim(v["d1phon"]), rtrim(v["d1fax"])
}

// PORT-NOTE: [A WRITE that meets a duplicate key stops the RPG program; the port answers AlreadyExists]
// ADDREC checks for the key with CHAIN first (nw100r.rpgle:158) and then WRITEs with no error
// indicator, so two jobs adding the same key at once end the loser's program with a runtime error.
// The port returns AlreadyExists for it and keeps the screen.
func (x *session) addKey(ctx context.Context, key Key, vals map[string]string) (*Output, error) {
	if key == KeyCF12 || key == KeyCF03 {
		return x.subDone(ctx)
	}
	ind := &x.st.Ind
	ind.CustExists, ind.CustReq = false, false
	cust := vals["d1cust"]
	if domain.IsBlank(cust) {
		ind.Error, ind.CustReq = true, true
		return x.showDtlrec(vals, "")
	}
	// The duplicate check also finds the logically deleted customers.
	_, found, err := x.s.repo.Get(ctx, cust)
	if err != nil {
		return nil, err
	}
	if found {
		ind.Error, ind.CustExists = true, true
		return x.showDtlrec(vals, "")
	}
	ind.EdtChk(vals["d1name"], vals["d1cnty"], vals["d1phon"], vals["d1fax"])
	if ind.Error {
		return x.showDtlrec(vals, "")
	}
	today, err := domain.Udate(x.s.clock.Now())
	if err != nil {
		return nil, err
	}
	c := domain.Customer{Cust: rtrim(cust), Stat: "", CrDt: today, ChDt: today, ChUs: x.s.users.JobUser(ctx)}
	moveFil(&c, vals)
	if err := x.s.repo.Insert(ctx, c); err != nil {
		return nil, err
	}
	x.msglin = domain.MoveMsg(x.msglin, 3)
	return x.subDone(ctx)
}

// PORT-NOTE: [DLTREC tests only F12] CF03 is declared by the display file but never tested after
// EXFMT DLTREC (nw100r.rpgle:188), so it answers like Enter, as the original does.
// Dltrec is a key on DLTREC.
func (s *Service) Dltrec(ctx context.Context, in KeyIn) (*Output, error) {
	x, started, err := s.begin(in.State, in.Lda)
	if err != nil {
		return nil, err
	}
	if started {
		return x.start(ctx)
	}
	if x.st.At != NextDltrec {
		return nil, domain.ErrWrongScreen(x.st.At)
	}
	conf := in.Fields["d2conf"]
	if err := checkLen("d2conf", conf, 1); err != nil {
		return nil, err
	}
	vals, err := x.receive("DLTREC", in.Key, map[string]string{"d2conf": conf})
	if err != nil {
		return nil, err
	}
	if in.Key == KeyCF12 || vals["d2conf"] != "Y" {
		return x.subDone(ctx)
	}
	// TPK07: a logical delete, CMSTAT = 'D', instead of DELETE.
	read, err := x.st.Rec.customer()
	if err != nil {
		return nil, err
	}
	next := read
	next.Stat = "D"
	if next.ChDt, err = domain.Udate(s.clock.Now()); err != nil {
		return nil, err
	}
	next.ChUs = s.users.JobUser(ctx)
	ok, err := s.repo.UpdateIfUnchanged(ctx, read, next)
	if err != nil {
		return nil, err
	}
	if !ok {
		cur, found, err := s.repo.Get(ctx, read.Cust)
		if err != nil {
			return nil, err
		}
		if !found {
			x.msglin = domain.MoveMsg(x.msglin, 1)
			return x.subDone(ctx)
		}
		x.st.Rec = toImage(cur)
		return x.showDltrec(cur, screenstate.ConflictMessage)
	}
	x.msglin = domain.MoveMsg(x.msglin, 4)
	return x.subDone(ctx)
}
