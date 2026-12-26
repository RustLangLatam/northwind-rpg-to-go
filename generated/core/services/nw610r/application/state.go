package application

import (
	"errors"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/pkg/screenstate"
)

// Screens the program can be waiting on.
const (
	modeSfl = "S" // EXFMT SFLCTL (FMT01 written before it)
	modeLin = "L" // EXFMT LINCTL (inside DSPORD, called by PRCOPT)
)

// Values of `next`.
const (
	NextSflctl = "SFLCTL"
	NextLinctl = "LINCTL"
	NextReturn = "return"
)

// state is what the RPG program keeps between two screens (its static fields). It is
// sealed with pkg/screenstate: the client holds it and cannot edit it.
type state struct {
	V       int                `json:"v"`
	Dev     screenstate.Device `json:"dev"`
	Mode    string             `json:"mode"`
	C1Cust  string             `json:"c1"`   // C1CUST A5
	SvCust  string             `json:"sv"`   // SVCUST A5, the filter of the last load
	Msglin  string             `json:"msg"`  // MSGLIN A78
	S1Cnam  string             `json:"s1"`   // S1CNAM A20, static: MOVEL '*UNKNOWN' keeps its tail
	Seed    string             `json:"seed"` // S1CNAM when the last load began
	L1Name  string             `json:"l1"`   // L1NAME A25, static like S1CNAM
	HasRows bool               `json:"rows"` // indicator 31 as the last load set it
	Pending []pending          `json:"pend,omitempty"`
}

// pending is a changed subfile row the READC loop has not read yet (PRCOPT stopped at a
// DSPORD screen).
type pending struct {
	Opt  string `json:"o"`
	Ord  string `json:"n"`
	Cnam string `json:"c"`
}

const stateVersion = 1

func newState() *state {
	return &state{
		V:      stateVersion,
		Mode:   modeSfl,
		C1Cust: domain.Fit(domain.CustLen, ""),
		SvCust: domain.Fit(domain.CustLen, ""),
		Msglin: domain.Fit(domain.MsgLen, ""),
		S1Cnam: domain.Fit(domain.CnamLen, ""),
		Seed:   domain.Fit(domain.CnamLen, ""),
		L1Name: domain.Fit(domain.NameLen, ""),
	}
}

// valid is the check of a state the service sealed itself (a stale or foreign shape is
// refused rather than trusted).
func (st *state) valid() bool {
	if st.V != stateVersion || (st.Mode != modeSfl && st.Mode != modeLin) {
		return false
	}
	return len([]rune(st.C1Cust)) == domain.CustLen && len([]rune(st.SvCust)) == domain.CustLen &&
		len([]rune(st.Msglin)) == domain.MsgLen && len([]rune(st.S1Cnam)) == domain.CnamLen &&
		len([]rune(st.Seed)) == domain.CnamLen && len([]rune(st.L1Name)) == domain.NameLen &&
		len(st.Pending) <= domain.SflPageSize
}

// sflToken is the page token of SFLREC: the filter of the load, the first row of the page
// and the S1CNAM the load began with (the rows depend on it).
type sflToken struct {
	K    string `json:"k"`
	Cust string `json:"c"`
	Off  int    `json:"o"`
	Seed string `json:"s"`
}

// linToken is the page token of LINSFL: the order, the first line of the page and the
// L1NAME the DSPORD loop began with.
type linToken struct {
	K   string `json:"k"`
	Ord string `json:"n"`
	Off int    `json:"o"`
	L1  string `json:"l"`
}

const (
	kindSfl = "SFL"
	kindLin = "LIN"
)

func (s *Service) seal(v any) (string, error) {
	var out string
	var err error
	switch t := v.(type) {
	case *state:
		out, err = screenstate.Seal(s.cfg, *t)
	case sflToken:
		out, err = screenstate.Seal(s.cfg, t)
	case linToken:
		out, err = screenstate.Seal(s.cfg, t)
	default:
		err = errors.New("application: unsupported sealed value")
	}
	return out, err
}

// open reads the sealed state. empty is true for the program's start (no state).
func (s *Service) open(raw string) (st *state, empty bool, err error) {
	v, err := screenstate.Open[state](s.cfg, raw)
	switch {
	case errors.Is(err, screenstate.ErrEmpty):
		return nil, true, nil
	case err != nil:
		return nil, false, domain.InvalidArgument(domain.CodeInvalidState, "screen_state is not a state this service sealed or it was changed")
	}
	if !v.valid() {
		return nil, false, domain.InvalidArgument(domain.CodeInvalidState, "screen_state is not a state of this program version")
	}
	return &v, false, nil
}

func (s *Service) openSflToken(raw string) (sflToken, error) {
	if raw == "" {
		return sflToken{}, domain.InvalidArgument(domain.CodeInvalidToken, "page_token is required for SFLREC")
	}
	t, err := screenstate.Open[sflToken](s.cfg, raw)
	if err != nil || t.K != kindSfl || len([]rune(t.Cust)) != domain.CustLen || len([]rune(t.Seed)) != domain.CnamLen || t.Off < 0 {
		return sflToken{}, domain.InvalidArgument(domain.CodeInvalidToken, "page_token is not a SFLREC page token of this service")
	}
	return t, nil
}

func (s *Service) openLinToken(raw string) (linToken, error) {
	if raw == "" {
		return linToken{}, domain.InvalidArgument(domain.CodeInvalidToken, "page_token is required for LINSFL")
	}
	t, err := screenstate.Open[linToken](s.cfg, raw)
	if err != nil || t.K != kindLin || len([]rune(t.L1)) != domain.NameLen || t.Off < 0 {
		return linToken{}, domain.InvalidArgument(domain.CodeInvalidToken, "page_token is not a LINSFL page token of this service")
	}
	return t, nil
}
