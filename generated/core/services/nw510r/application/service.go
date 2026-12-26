// Package application ports the logic of NW510R: the employee territories screen
// program. Every RPG subroutine is a method of run, which carries the program's fields
// and indicators for one call.
package application

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw510r/domain"
	"milton_prism/core/services/nw510r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/rpgops"
	"milton_prism/pkg/screenstate"
)

const (
	phaseSflctl = domain.ScreenSflctl
	phaseAddrec = domain.ScreenAddrec
	phaseEnd    = "END"
)

// State is what the RPG program keeps in its fields between two screens. It is sealed
// with pkg/screenstate and travels as the opaque screen_state.
type State struct {
	Pemp   int32  `json:"pemp"`
	H1Name string `json:"h1name"`
	Phase  string `json:"phase"`
	// S1Desc is the program field S1DESC: MOVEL without the P extender leaves the
	// positions a shorter value does not reach, so it carries over from row to row and
	// from call to call.
	S1Desc string             `json:"s1desc"`
	Dev    screenstate.Device `json:"dev"`
}

type pageToken struct {
	Pemp   int32  `json:"pemp"`
	Offset int    `json:"offset"`
	S1Desc string `json:"s1desc"` // S1DESC when the subfile was loaded
}

// Refused is a read the display station refused (VALUES): the call answers it with the
// sealed state that holds the refused input.
type Refused struct {
	Refusal *screenstate.Refusal
	Sealed  string
}

func (r *Refused) Error() string { return r.Refusal.Error() }

// Service is the application layer.
type Service struct {
	repo    ports.Repository
	cfg     screenstate.Config
	formats map[string]screenstate.Format
}

// NewService builds the service; descriptor is the embedded screen descriptor.
func NewService(repo ports.Repository, cfg screenstate.Config, descriptor []byte) (*Service, error) {
	f, err := screenstate.FormatsFromDescriptor(descriptor)
	if err != nil {
		return nil, fmt.Errorf("nw510r: screen descriptor: %w", err)
	}
	for _, name := range []string{"SFLREC", "SFLCTL", "ADDREC"} {
		if _, ok := f[name]; !ok {
			return nil, fmt.Errorf("nw510r: screen descriptor has no format %s", name)
		}
	}
	return &Service{repo: repo, cfg: cfg, formats: f}, nil
}

// ControlInput is a key pressed on SFLCTL (or on FMT01, which is shown with it).
type ControlInput struct {
	Pemp  int32
	Key   string
	State string
}

// SubfileInput is a page request (no rows, Enter) or the key pressed with changed rows.
type SubfileInput struct {
	Pemp      int32
	Key       string
	State     string
	PageToken string
	Rows      []domain.Row
}

// AddInput is a key pressed on ADDREC.
type AddInput struct {
	Pemp   int32
	Key    string
	State  string
	A1Code string
}

// ---- RPG fields ----

// char builds a fixed-length character field.
//
// PORT-GAP: [Non-ASCII characters are not single-byte fields] rpgops.Char holds only
// 7-bit characters, so a value with an accented letter is cut or padded by characters
// instead of EBCDIC bytes and does not take part in the MOVEL carry-over of S1DESC.
func char(n int, s string) rpgops.Char {
	if c, err := rpgops.NewChar(n, s); err == nil {
		return c
	}
	c, _ := rpgops.NewChar(n, "")
	return c
}

// fixed is char as a string, with the non-ASCII fallback of the PORT-GAP above.
func fixed(n int, s string) string {
	if c, err := rpgops.NewChar(n, s); err == nil {
		return c.String()
	}
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	for len(r) < n {
		r = append(r, ' ')
	}
	return string(r)
}

// ---- state handling ----

func (s *Service) open(state string, pemp int32) (st State, started bool, err error) {
	if pemp < domain.EmployeeMin || pemp > domain.EmployeeMax {
		return st, false, domain.Invalid(domain.CodeInvalidEmployee,
			fmt.Sprintf("pemp must be an employee number from %d to %d", domain.EmployeeMin, domain.EmployeeMax))
	}
	st, err = screenstate.Open[State](s.cfg, state)
	switch {
	case errors.Is(err, screenstate.ErrEmpty):
		return State{Pemp: pemp}, true, nil
	case err != nil:
		return st, false, domain.Invalid(domain.CodeInvalidState, "screen_state is not valid; start the program again with an empty one")
	}
	if st.Phase == phaseEnd {
		return State{Pemp: pemp}, true, nil // LR was set: the next call is a new run
	}
	if st.Pemp != pemp {
		return st, false, domain.Invalid(domain.CodeInvalidState, "pemp differs from the one the screen_state was sealed for")
	}
	return st, false, nil
}

// validKey accepts the keys of the screen; an unset key is Enter (the enum's zero value).
func validKey(key *string, allowed ...string) error {
	if *key == "" {
		*key = domain.KeyEnter
	}
	for _, a := range allowed {
		if *key == a {
			return nil
		}
	}
	return domain.Invalid(domain.CodeInvalidKey, "key "+*key+" is not enabled on this screen")
}

// run is one call of the program: its fields and indicators.
type run struct {
	s   *Service
	ctx context.Context
	st  State

	msglin rpgops.Char // MSGLIN, 78
	rows   []domain.Row
	// s1descStart is S1DESC when the last LODSFL began (it positions a page re-read).
	s1descStart string

	// Indicators, named after their role.
	subfileDisplay    bool // 31 SFLDSP
	subfileDisplayCtl bool // 32 SFLDSPCTL
	subfileClear      bool // 33 SFLCLR
	subfileEnd        bool // 34 SFLEND
	codeNotFound      bool // 51 ERRMSG Code not found
	alreadyAssigned   bool // 52 ERRMSG Already assigned

	shownMsg string // the message line as FMT01 was written
	loaded   bool
	a1code   string
	ended    bool
	next     string
}

func (s *Service) newRun(ctx context.Context, st State) *run {
	return &run{s: s, ctx: ctx, st: st, msglin: char(domain.MsgLinLen, "")}
}

func (r *run) setMsg(text string) {
	// MOVEL MSG(n) MSGLIN: the 50 characters replace the left of the line.
	r.msglin = rpgops.MovelCC(r.msglin, char(domain.MsgLen, text), false)
}

// start is the program before the first EXFMT: Z-ADD PEMP H1KEY, CHAIN EMPMST,
// LODSFL, then MAIN.
func (r *run) start() error {
	name, found, err := r.s.repo.EmployeeLastName(r.ctx, r.st.Pemp)
	if err != nil {
		return err
	}
	h1name := char(domain.NameLen, "")
	if !found { // *IN92 = *ON
		h1name = rpgops.MovelCC(h1name, char(domain.MsgLen, domain.Messages[0]), false)
	} else {
		h1name = rpgops.MovelCC(h1name, char(20, name), false)
	}
	r.st.H1Name = h1name.String()
	if err := r.lodsfl(); err != nil {
		return err
	}
	return r.mainLoop()
}

// h1key is Z-ADD PEMP H1KEY.
func (r *run) h1key() (int64, error) {
	pempPic, err := rpgops.NewPic(5, 0) // PEMP and H1KEY: 5,0
	if err != nil {
		return 0, err
	}
	d, _, err := pempPic.ParseDec(strconv.Itoa(int(r.st.Pemp)), cobolnum.Truncation)
	if err != nil {
		return 0, fmt.Errorf("pemp: %w", err)
	}
	res, err := rpgops.ZAdd(pempPic, d.Num(), false)
	if err != nil {
		return 0, fmt.Errorf("h1key: %w", err)
	}
	return strconv.ParseInt(res.Plain(), 10, 64)
}

// loadRows is the READE loop of LODSFL: one row per territory of the employee. S1DESC
// starts as s1desc and carries over between rows. It returns S1DESC at the end.
func (s *Service) loadRows(ctx context.Context, pemp int32, s1desc string) ([]domain.Row, string, error) {
	codes, err := s.repo.Territories(ctx, pemp)
	if err != nil {
		return nil, "", err
	}
	rrnPic, err := rpgops.NewPic(4, 0) // RRN 4,0
	if err != nil {
		return nil, "", err
	}
	zero, err := cobolnum.ParseNum("0")
	if err != nil {
		return nil, "", err
	}
	one, err := cobolnum.ParseNum("1")
	if err != nil {
		return nil, "", err
	}
	rrn, err := rpgops.ZAdd(rrnPic, zero, false) // Z-ADD 0 RRN
	if err != nil {
		return nil, "", err
	}
	desc := char(domain.DescLen, s1desc)
	rows := make([]domain.Row, 0, len(codes))
	memo := map[string]struct {
		desc  string
		found bool
	}{}
	for _, code := range codes {
		if rrn, err = rpgops.Add(rrnPic, rrn.Num(), one, false); err != nil { // ADD 1 RRN
			return nil, "", err
		}
		wcode := fixed(domain.CodeLen, code) // MOVE *BLANKS WCODE / MOVEL ETTERR WCODE
		hit, ok := memo[wcode]
		if !ok { // CHAIN CTKEY CODTBLR 93, once per distinct code
			d, found, err := s.repo.CodeDescription(ctx, domain.TerritoryType, wcode)
			if err != nil {
				return nil, "", err
			}
			hit = struct {
				desc  string
				found bool
			}{d, found}
			memo[wcode] = hit
		}
		if !hit.found { // *IN93 = *ON
			desc = rpgops.MovelCC(desc, char(12, domain.NotOnFile), false)
		} else {
			desc = rpgops.MovelCC(desc, char(60, hit.desc), false)
		}
		rows = append(rows, domain.Row{Opt: " ", Code: wcode, Desc: fixed(domain.DescLen, desc.String())})
	}
	return rows, desc.String(), nil
}

// lodsfl is subroutine LODSFL.
func (r *run) lodsfl() error {
	r.subfileClear = true                                                       // SETON 33
	r.st.Dev = r.st.Dev.Wrote("SFLREC", nil)                                    // WRITE SFLCTL clears the subfile
	r.subfileDisplay, r.subfileDisplayCtl, r.subfileClear = false, false, false // SETOF 313233
	r.s1descStart = r.st.S1Desc
	rows, s1desc, err := r.s.loadRows(r.ctx, r.st.Pemp, r.st.S1Desc)
	if err != nil {
		return err
	}
	r.rows, r.st.S1Desc = rows, s1desc
	r.subfileDisplayCtl, r.subfileEnd = true, true // SETON 3234
	if len(rows) > 0 {                             // RRN IFGT 0
		r.subfileDisplay = true // SETON 31
	} else {
		r.setMsg(domain.Messages[1])
	}
	r.loaded = true
	return nil
}

// mainLoop is MAIN: WRITE FMT01, MOVE *BLANKS MSGLIN, EXFMT SFLCTL (the write half).
func (r *run) mainLoop() error {
	r.shownMsg = r.msglin.Trimmed()
	r.st.Dev = r.st.Dev.Wrote("FMT01", map[string]string{"msglin": r.msglin.String()})
	r.msglin = char(domain.MsgLinLen, "") // MOVE *BLANKS MSGLIN
	key, err := r.h1key()
	if err != nil {
		return err
	}
	r.st.Dev = r.st.Dev.Wrote("SFLCTL", map[string]string{"h1key": strconv.FormatInt(key, 10), "h1name": r.st.H1Name})
	r.st.Phase, r.next = phaseSflctl, domain.ScreenSflctl
	return nil
}

// prcopt is subroutine PRCOPT: READC over the changed rows, option 4 removes.
func (r *run) prcopt() error {
	dev, changed := r.st.Dev.ChangedRows("SFLREC")
	r.st.Dev = dev
	four := char(1, "4")
	for _, row := range changed { // READC SFLREC 91
		r.st.S1Desc = fixed(domain.DescLen, row["s1desc"]) // READC brings the record's fields into S1DESC
		if !char(1, row["s1opt"]).Equal(four) {            // S1OPT IFEQ '4'
			continue
		}
		wcode := fixed(domain.CodeLen, row["s1code"])
		removed, err := r.s.repo.RemoveTerritory(r.ctx, r.st.Pemp, wcode) // CHAIN LNKKY2 + DELETE
		if err != nil {
			return err
		}
		if removed { // N92
			r.setMsg(domain.Messages[2])
		}
	}
	return nil
}

// addlnk is the first half of ADDLNK: MOVE *BLANKS A1CODE, EXFMT ADDREC (write).
func (r *run) addlnk() {
	r.a1code = fixed(domain.CodeLen, "")
	r.st.Dev = r.st.Dev.Wrote("ADDREC", map[string]string{"a1code": r.a1code})
	r.st.Phase, r.next = phaseAddrec, domain.ScreenAddrec
}

// addValidate is ADDLNK after the EXFMT of ADDREC returned Enter. It returns true when
// the territory was added (GOTO ADDX), false to show ADDREC again (GOTO ADD1).
func (r *run) addValidate(a1code string) (bool, error) {
	r.codeNotFound, r.alreadyAssigned = false, false // SETOFF 5152
	wcode := fixed(domain.CodeLen, a1code)
	r.a1code = wcode
	_, found, err := r.s.repo.CodeDescription(r.ctx, domain.TerritoryType, wcode)
	if err != nil {
		return false, err
	}
	if !found { // *IN93 = *ON
		r.codeNotFound = true // SETON 51
		return false, r.redisplay(domain.MsgCodeNotFound)
	}
	exists, err := r.s.repo.HasTerritory(r.ctx, r.st.Pemp, wcode)
	if err != nil {
		return false, err
	}
	if exists { // *IN92 = *OFF
		r.alreadyAssigned = true // SETON 52
		return false, r.redisplay(domain.MsgAlreadyAssigned)
	}
	if err := r.s.repo.AddTerritory(r.ctx, r.st.Pemp, wcode); err != nil {
		if domainerr.Is(err, domainerr.AlreadyExists) {
			// PORT-NOTE: [A record added by another job in between shows as already assigned] the
			// RPG program would stop on the duplicate key at WRITE; the port shows ERRMSG 52,
			// the state the CHAIN of a moment later would have found. Not replayed (unverified).
			r.alreadyAssigned = true
			return false, r.redisplay(domain.MsgAlreadyAssigned)
		}
		return false, err
	}
	r.setMsg(domain.Messages[3])
	return true, nil
}

// redisplay writes ADDREC again with an ERRMSG: the message line shows the text, the
// field keeps what was typed.
func (r *run) redisplay(msg string) error {
	r.shownMsg = msg
	r.st.Dev = r.st.Dev.Wrote("ADDREC", map[string]string{"a1code": r.a1code})
	r.st.Phase, r.next = phaseAddrec, domain.ScreenAddrec
	return nil
}

// afterAdd is what follows ADDLNK in the mainline: PRCOPT, LODSFL, GOTO MAIN.
func (r *run) afterAdd() error {
	if err := r.prcopt(); err != nil {
		return err
	}
	if err := r.lodsfl(); err != nil {
		return err
	}
	return r.mainLoop()
}

// finish is GOTO ENDPGM / SETON LR.
func (r *run) finish() {
	r.ended = true
	r.st.Phase, r.next = phaseEnd, domain.ScreenReturn
}

// dispatch is the mainline after EXFMT SFLCTL returned with key.
func (r *run) dispatch(key string) error {
	switch key {
	case domain.KeyCF03, domain.KeyCF12: // 03 GOTO ENDPGM / 12 GOTO ENDPGM
		r.finish()
		return nil
	case domain.KeyCF06: // 06 EXSR ADDLNK
		r.addlnk()
		return nil
	}
	return r.afterAdd() // EXSR PRCOPT, EXSR LODSFL, GOTO MAIN
}

func (r *run) token(offset int) (string, error) {
	return screenstate.Seal(r.s.cfg, pageToken{Pemp: r.st.Pemp, Offset: offset, S1Desc: r.s1descStart})
}

func pageOf(rows []domain.Row, offset int) ([]domain.Row, bool) {
	if offset >= len(rows) {
		return nil, true
	}
	end := min(offset+domain.PageSize, len(rows))
	return rows[offset:end], end >= len(rows)
}

func (r *run) page(offset int) (*domain.Page, error) {
	pg, end := pageOf(r.rows, offset)
	p := &domain.Page{Rows: append([]domain.Row(nil), pg...), End: end}
	if !end {
		t, err := r.token(offset + domain.PageSize)
		if err != nil {
			return nil, err
		}
		p.NextToken = t
	}
	return p, nil
}

func (r *run) outcome() (domain.Outcome, error) {
	sealed, err := screenstate.Seal(r.s.cfg, r.st)
	if err != nil {
		return domain.Outcome{}, fmt.Errorf("seal state: %w", err)
	}
	key, err := r.h1key()
	if err != nil {
		return domain.Outcome{}, err
	}
	o := domain.Outcome{
		Status: "OK", Next: r.next, Message: r.shownMsg, MsgLin: fixed(domain.MsgLinLen, r.shownMsg),
		H1Key: key, H1Name: r.st.H1Name,
		SubfileDisplay: r.subfileDisplay, SubfileDisplayCtl: r.subfileDisplayCtl,
		SubfileClear: r.subfileClear, SubfileEnd: r.subfileEnd,
		CodeNotFound: r.codeNotFound, AlreadyAssigned: r.alreadyAssigned,
		A1Code: r.a1code, State: sealed, Loaded: r.loaded,
	}
	if r.ended {
		o.ReturnPemp = r.st.Pemp // USING PEMP as the program leaves it
	}
	if r.loaded {
		if o.PageToken, err = r.token(0); err != nil {
			return domain.Outcome{}, err
		}
		if o.Page, err = r.page(0); err != nil {
			return domain.Outcome{}, err
		}
	}
	return o, nil
}

// refusal seals the Device the display station refused with into the error.
func (r *run) refusal(err error) error {
	var ref *screenstate.Refusal
	if !errors.As(err, &ref) {
		return err
	}
	st := r.st
	st.Dev = ref.Device
	sealed, serr := screenstate.Seal(r.s.cfg, st)
	if serr != nil {
		return fmt.Errorf("seal state: %w", serr)
	}
	return &Refused{Refusal: ref, Sealed: sealed}
}

// ---- use cases ----

// Program is the program-level call: validate PEMP and run the program up to its first
// screen. It reports whether the employee is on file.
func (s *Service) Program(ctx context.Context, pemp int32) (string, error) {
	st, _, err := s.open("", pemp)
	if err != nil {
		return "", err
	}
	r := s.newRun(ctx, st)
	if err := r.start(); err != nil {
		return "", err
	}
	if strings.HasPrefix(r.st.H1Name, domain.Messages[0]) {
		return domain.Messages[0], nil
	}
	return "OK", nil
}

// Control handles a key on SFLCTL (FMT01 is shown with it and never read).
func (s *Service) Control(ctx context.Context, in ControlInput) (domain.Outcome, error) {
	if err := validKey(&in.Key, domain.KeyEnter, domain.KeyCF03, domain.KeyCF06, domain.KeyCF12); err != nil {
		return domain.Outcome{}, err
	}
	st, started, err := s.open(in.State, in.Pemp)
	if err != nil {
		return domain.Outcome{}, err
	}
	r := s.newRun(ctx, st)
	if started { // the program starting: the first screen, whatever the request's key is
		if err := r.start(); err != nil {
			return domain.Outcome{}, err
		}
		return r.outcome()
	}
	if st.Phase != phaseSflctl {
		return domain.Outcome{}, domain.Precondition(domain.CodeWrongScreen, "ADDREC is displayed: send the key to the Addrec rpc")
	}
	dev, _, err := r.st.Dev.Receive(s.formats["SFLCTL"], in.Key, nil)
	r.st.Dev = dev
	if err != nil {
		return domain.Outcome{}, r.refusal(err)
	}
	if err := r.dispatch(in.Key); err != nil {
		return domain.Outcome{}, err
	}
	return r.outcome()
}

// Subfile shows a page (no rows, Enter) or acts on the rows the user changed with key.
func (s *Service) Subfile(ctx context.Context, in SubfileInput) (domain.Outcome, error) {
	if err := validKey(&in.Key, domain.KeyEnter, domain.KeyCF03, domain.KeyCF06, domain.KeyCF12); err != nil {
		return domain.Outcome{}, err
	}
	st, started, err := s.open(in.State, in.Pemp)
	if err != nil {
		return domain.Outcome{}, err
	}
	r := s.newRun(ctx, st)
	if started {
		if err := r.start(); err != nil {
			return domain.Outcome{}, err
		}
		return r.outcome()
	}
	if st.Phase != phaseSflctl {
		return domain.Outcome{}, domain.Precondition(domain.CodeWrongScreen, "ADDREC is displayed: send the key to the Addrec rpc")
	}
	tok, err := screenstate.Open[pageToken](s.cfg, in.PageToken)
	if err != nil || tok.Pemp != in.Pemp || tok.Offset < 0 || tok.Offset > domain.SubfileMax {
		return domain.Outcome{}, domain.Invalid(domain.CodeInvalidToken, "page_token is not valid for this employee")
	}
	rows, _, err := s.loadRows(ctx, in.Pemp, tok.S1Desc)
	if err != nil {
		return domain.Outcome{}, err
	}
	r.rows, r.s1descStart = rows, tok.S1Desc
	pageMsg := ""
	offset := tok.Offset
	if offset >= len(rows) && len(rows) > 0 {
		// PORT-NOTE: [A page token past the end shows the last page with the system message]
		// the list shrank since the token was issued; the message text is the contract's
		// wording of the system's paging message (unverified on the host).
		offset = (len(rows) - 1) / domain.PageSize * domain.PageSize
		pageMsg = domain.MsgPastEnd
	}
	if len(in.Rows) == 0 && in.Key == domain.KeyEnter { // a page request: nothing is read
		p, err := r.page(offset)
		if err != nil {
			return domain.Outcome{}, err
		}
		o, err := r.outcome()
		if err != nil {
			return domain.Outcome{}, err
		}
		o.Next, o.Page, o.Message, o.MsgLin = domain.ScreenSflctl, p, pageMsg, fixed(domain.MsgLinLen, pageMsg)
		return o, nil
	}
	page, _ := pageOf(rows, offset)
	if len(in.Rows) > len(page) {
		return domain.Outcome{}, domain.Invalid(domain.CodeInvalidRows,
			fmt.Sprintf("rows holds %d rows but the page has %d", len(in.Rows), len(page)))
	}
	written := make([]map[string]string, len(in.Rows))
	sent := make([]map[string]string, len(in.Rows))
	for i, row := range in.Rows {
		w := page[i]
		if strings.TrimRight(row.Code, " ") != "" && !char(domain.CodeLen, row.Code).Equal(char(domain.CodeLen, w.Code)) {
			return domain.Outcome{}, domain.Conflict(domain.CodeListChanged, "the list changed since the page was shown; show it again")
		}
		if len(row.Opt) > 1 {
			return domain.Outcome{}, domain.Invalid(domain.CodeInvalidRows, "s1opt is 1 character long")
		}
		written[i] = map[string]string{"s1opt": w.Opt, "s1code": w.Code, "s1desc": w.Desc}
		sent[i] = map[string]string{"s1opt": row.Opt, "s1code": w.Code, "s1desc": w.Desc}
	}
	dev, err := r.st.Dev.ReceiveRows(s.formats["SFLREC"], in.Key, written, sent)
	r.st.Dev = dev
	if err != nil {
		return domain.Outcome{}, r.refusal(err)
	}
	dev, _, err = r.st.Dev.Receive(s.formats["SFLCTL"], in.Key, nil)
	r.st.Dev = dev
	if err != nil {
		return domain.Outcome{}, r.refusal(err)
	}
	r.loaded = false
	if err := r.dispatch(in.Key); err != nil {
		return domain.Outcome{}, err
	}
	return r.outcome()
}

// Add handles a key on ADDREC.
func (s *Service) Add(ctx context.Context, in AddInput) (domain.Outcome, error) {
	if err := validKey(&in.Key, domain.KeyEnter, domain.KeyCF03, domain.KeyCF12); err != nil {
		return domain.Outcome{}, err
	}
	st, started, err := s.open(in.State, in.Pemp)
	if err != nil {
		return domain.Outcome{}, err
	}
	r := s.newRun(ctx, st)
	if started {
		if err := r.start(); err != nil {
			return domain.Outcome{}, err
		}
		return r.outcome()
	}
	if st.Phase != phaseAddrec {
		return domain.Outcome{}, domain.Precondition(domain.CodeWrongScreen, "SFLCTL is displayed: send the key to the Sflctl rpc")
	}
	if len([]rune(in.A1Code)) > domain.CodeLen {
		return domain.Outcome{}, domain.Invalid(domain.CodeInvalidCode, fmt.Sprintf("a1code is at most %d characters", domain.CodeLen))
	}
	if _, err := rpgops.NewChar(domain.CodeLen, in.A1Code); err != nil {
		return domain.Outcome{}, domain.Invalid(domain.CodeInvalidCode, "a1code takes single-byte characters only")
	}
	dev, got, err := r.st.Dev.Receive(s.formats["ADDREC"], in.Key, map[string]string{"a1code": in.A1Code})
	r.st.Dev = dev
	if err != nil {
		return domain.Outcome{}, r.refusal(err)
	}
	if in.Key == domain.KeyCF03 || in.Key == domain.KeyCF12 { // 12 GOTO ADDX / 03 GOTO ADDX
		if err := r.afterAdd(); err != nil {
			return domain.Outcome{}, err
		}
		return r.outcome()
	}
	added, err := r.addValidate(got["a1code"])
	if err != nil {
		return domain.Outcome{}, err
	}
	if added {
		if err := r.afterAdd(); err != nil {
			return domain.Outcome{}, err
		}
	}
	return r.outcome()
}
