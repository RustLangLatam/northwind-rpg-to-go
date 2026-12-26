// Package application ports the NW190R customer selection window: the LOAD subroutine,
// the W1CTL control loop and the READC scan of the subfile.
package application

import (
	"context"
	"strings"

	"milton_prism/core/services/nw190r/domain"
	"milton_prism/core/services/nw190r/ports"
	"milton_prism/pkg/screenstate"
)

// RollPastMessage is the system's message for a page request past the first or last page.
const RollPastMessage = "Roll up or down past the first or last record."

// State is what the program keeps between two screens: SVPOS, the display condition of
// the subfile (indicator 31) and the display station's buffers.
type State struct {
	Device         screenstate.Device `json:"device"`
	Svpos          string             `json:"svpos"`
	SubfileDisplay bool               `json:"subfile_display"` // indicator 31 as the last LOAD left it
}

// PageRef names a page of W1SFL: the positioning value the subfile was loaded with and
// the offset of the page's first row.
type PageRef struct {
	Pos    string
	Offset int
}

// Screen is the control format W1CTL as the program writes it.
type Screen struct {
	Pos            string
	SubfileDisplay bool // indicator 31, SFLDSP
	ControlDisplay bool // indicator 32, SFLDSPCTL
	SubfileClear   bool // indicator 33, SFLCLR
	SubfileEnd     bool // indicator 34, SFLEND
	First          PageRef
}

// ControlResult is the outcome of a key on W1CTL.
type ControlResult struct {
	Return bool
	Pkey   string // PKEY as the program hands it back, when Return
	Screen Screen // the control format shown next, when not Return
}

// Page is one page of the subfile.
type Page struct {
	Rows    []domain.SflRow
	Next    *PageRef // nil on the last page
	End     bool
	Message string
}

// PageResult is the outcome of a key on W1SFL.
type PageResult struct {
	Return   bool
	Pkey     string
	Page     Page
	Continue *Screen // set when the program wrote W1CTL again after the READC scan
}

// Service is the NW190R program.
type Service struct {
	repo    ports.CustomerRepository
	formats map[string]screenstate.Format
}

// New builds the service from the repository and the display station's formats.
func New(repo ports.CustomerRepository, formats map[string]screenstate.Format) *Service {
	return &Service{repo: repo, formats: formats}
}

func keyName(k domain.Key) string {
	if k == domain.KeyCF12 {
		return "CF12"
	}
	return "ENTER"
}

// Pkey validates a PKEY value (5 characters) and returns it as the fixed field.
func Pkey(s string) (string, error) {
	if err := domain.CheckLen("PKEY", s, domain.KeyLen); err != nil {
		return "", err
	}
	return domain.Fit(domain.KeyLen, s), nil
}

func pos20(s string) (string, error) {
	if err := domain.CheckLen("W1POS", s, domain.PosLen); err != nil {
		return "", err
	}
	return domain.Fit(domain.PosLen, s), nil
}

// Run is the program called with no terminal: it does the work before its first EXFMT
// (the LOAD of the first screen) and hands PKEY back unchanged.
//
// PORT-GAP: [A called NW190R cannot wait for a user's choice] The program ends only when
// the user selects a row or presses F12, which needs the screens of Nw190rScreen; this
// rpc returns PKEY as the program holds it before any selection.
func (s *Service) Run(ctx context.Context, pkey string) (string, error) {
	p, err := Pkey(pkey)
	if err != nil {
		return "", err
	}
	if _, err := s.repo.ListFrom(ctx, domain.Fit(domain.PosLen, ""), domain.SflSize); err != nil {
		return "", err
	}
	return p, nil
}

// Start is the program before the read of its first EXFMT W1CTL: W1POS blank, LOAD.
func (s *Service) Start(ctx context.Context) (State, Screen, error) {
	var st State
	scr, err := s.load(ctx, &st, domain.Fit(domain.PosLen, ""))
	if err != nil {
		return State{}, Screen{}, err
	}
	return st, scr, nil
}

// load is the LOAD subroutine: SFLCLR, SVPOS = W1POS, SETLL at the position, READ up to
// 300 records into the subfile, then SFLDSPCTL and SFLEND on and SFLDSP when RRN > 0.
// The subfile rows themselves are not kept: a page is read again from the file.
func (s *Service) load(ctx context.Context, st *State, pos string) (Screen, error) {
	rows, err := s.repo.ListFrom(ctx, pos, domain.SflSize)
	if err != nil {
		return Screen{}, err
	}
	st.Svpos = pos
	st.SubfileDisplay = len(rows) > 0
	st.Device = st.Device.Wrote(domain.FormatSfl, nil)
	return s.control(st, pos), nil
}

// control is the output operation of W1CTL: the device records what is shown.
func (s *Service) control(st *State, pos string) Screen {
	st.Device = st.Device.Wrote(domain.FormatCtl, map[string]string{"w1pos": pos})
	return Screen{
		Pos:            pos,
		SubfileDisplay: st.SubfileDisplay,
		ControlDisplay: true,
		SubfileClear:   false, // SETOFF 33 runs after the clearing WRITE of LOAD
		SubfileEnd:     true,
		First:          PageRef{Pos: st.Svpos},
	}
}

// PressControl runs what the program does after a key on W1CTL. A *screenstate.Refusal
// error means the display station refused the input; the state is unchanged.
func (s *Service) PressControl(ctx context.Context, st State, key domain.Key, w1pos, pkey string) (State, ControlResult, error) {
	if _, err := pos20(w1pos); err != nil {
		return st, ControlResult{}, err
	}
	ret, err := Pkey(pkey)
	if err != nil {
		return st, ControlResult{}, err
	}
	dev, in, err := st.Device.Receive(s.formats[domain.FormatCtl], keyName(key), map[string]string{"w1pos": w1pos})
	if err != nil {
		return st, ControlResult{}, err
	}
	st.Device = dev
	if key == domain.KeyCF12 { // C 12 GOTO DONE: PKEY unchanged
		return st, ControlResult{Return: true, Pkey: ret}, nil
	}
	pos, err := pos20(in["w1pos"])
	if err != nil {
		return st, ControlResult{}, err
	}
	if !domain.SameField(pos, st.Svpos) { // W1POS IFNE SVPOS: LOAD, GOTO AGAIN
		scr, err := s.load(ctx, &st, pos)
		if err != nil {
			return st, ControlResult{}, err
		}
		return st, ControlResult{Screen: scr}, nil
	}
	if sel, ok := s.scan(&st); ok {
		return st, ControlResult{Return: true, Pkey: sel}, nil
	}
	return st, ControlResult{Screen: s.control(&st, pos)}, nil
}

// scan is the READC loop: the first changed row whose W1OPT is 1 moves its W1KEY to PKEY.
func (s *Service) scan(st *State) (string, bool) {
	dev, rows := st.Device.ChangedRows(domain.FormatSfl)
	st.Device = dev
	for _, r := range rows {
		if !domain.SameField(domain.Fit(domain.OptLen, r["w1opt"]), "1") {
			continue
		}
		return domain.Fit(domain.KeyLen, r["w1key"]), true // MOVEL W1KEY PKEY, GOTO DONE
	}
	return "", false
}

// PressSubfile runs a key pressed with the changed rows of the page at ref. A
// *screenstate.Refusal error means the display station refused a row; the state is
// unchanged.
func (s *Service) PressSubfile(ctx context.Context, st State, ref PageRef, key domain.Key, rows []domain.SflRow, pkey string) (State, PageResult, error) {
	ret, err := Pkey(pkey)
	if err != nil {
		return st, PageResult{}, err
	}
	pos, err := pos20(ref.Pos)
	if err != nil {
		return st, PageResult{}, err
	}
	all, err := s.repo.ListFrom(ctx, pos, domain.SflSize)
	if err != nil {
		return st, PageResult{}, err
	}
	page := buildPage(pos, all, ref.Offset)
	written := make([]map[string]string, 0, len(rows))
	sent := make([]map[string]string, 0, len(rows))
	for _, r := range rows {
		w, ok := onPage(page.Rows, r.Key)
		if !ok {
			return st, PageResult{}, domain.Invalid("a row sent is not on the page of page_token: its W1KEY is not one of the page's rows")
		}
		written = append(written, map[string]string{"w1opt": w.Opt, "w1key": w.Key, "w1name": w.Name})
		sent = append(sent, map[string]string{"w1opt": r.Opt})
	}
	dev, err := st.Device.ReceiveRows(s.formats[domain.FormatSfl], keyName(key), written, sent)
	if err != nil {
		return st, PageResult{}, err
	}
	st.Device = dev
	if key == domain.KeyCF12 {
		return st, PageResult{Return: true, Pkey: ret, Page: page}, nil
	}
	if sel, ok := s.scan(&st); ok {
		return st, PageResult{Return: true, Pkey: sel, Page: page}, nil
	}
	res := PageResult{Page: page}
	if len(rows) > 0 { // GOTO AGAIN: EXFMT W1CTL writes the control format again
		scr := s.control(&st, st.Svpos)
		res.Continue = &scr
	}
	return st, res, nil
}

func onPage(rows []domain.SflRow, key string) (domain.SflRow, bool) {
	want := strings.TrimRight(key, " ")
	for _, r := range rows {
		if strings.TrimRight(r.Key, " ") == want {
			return r, true
		}
	}
	return domain.SflRow{}, false
}

// ReadPage returns the page at ref for a page request that carries no key press.
func (s *Service) ReadPage(ctx context.Context, ref PageRef) (Page, error) {
	pos, err := pos20(ref.Pos)
	if err != nil {
		return Page{}, err
	}
	all, err := s.repo.ListFrom(ctx, pos, domain.SflSize)
	if err != nil {
		return Page{}, err
	}
	return buildPage(pos, all, ref.Offset), nil
}

// buildPage cuts the SFLPAG rows at offset out of the loaded subfile. An offset past the
// last row shows the last page with the system's roll message.
func buildPage(pos string, all []domain.Customer, offset int) Page {
	var p Page
	if offset < 0 {
		offset = 0
	}
	if offset > 0 && offset >= len(all) {
		offset = (len(all) - 1) / domain.PageSize * domain.PageSize
		if len(all) == 0 {
			offset = 0
		}
		p.Message = RollPastMessage
	}
	end := min(offset+domain.PageSize, len(all))
	p.Rows = make([]domain.SflRow, 0, end-offset)
	for _, c := range all[offset:end] {
		p.Rows = append(p.Rows, domain.SflRow{Opt: " ", Key: c.Key, Name: c.Name}) // MOVE *BLANK W1OPT
	}
	p.End = end >= len(all)
	if !p.End {
		p.Next = &PageRef{Pos: pos, Offset: end}
	}
	return p
}
