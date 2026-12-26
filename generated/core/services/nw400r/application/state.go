// Package application ports program NW400R: the list with its subfile, the change, add,
// display and delete screens and the file operations behind them. Calls are stateless:
// what the RPG program keeps in its fields between two EXFMTs travels in the sealed State.
package application

import (
	"fmt"

	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/screenstate"
)

// Key is the key that submitted a screen.
type Key int

// The keys of the contract's key enum.
const (
	KeyEnter Key = iota
	KeyCF03
	KeyCF12
	KeyRollUp
	KeyCF06
)

// Name is the key as the display station knows it.
func (k Key) Name() string {
	switch k {
	case KeyCF03:
		return "CF03"
	case KeyCF12:
		return "CF12"
	case KeyRollUp:
		return "ROLLUP"
	case KeyCF06:
		return "CF06"
	}
	return "ENTER"
}

// The screen the program is waiting at (what its last EXFMT wrote).
const (
	ScreenList   = "SFLCTL"
	ScreenDetail = "DTLREC"
	ScreenDelete = "DLTREC"
	NextReturn   = "return"
)

// Image is the record as the screen showed it (the optimistic-write image).
type Image struct {
	Prd  int64  `json:"prd"`
	Name string `json:"name"`
	Sup  int64  `json:"sup"`
	Catg int64  `json:"catg"`
	Qpu  string `json:"qpu"`
	Pric string `json:"pric"`
	Stck int64  `json:"stck"`
	Onor int64  `json:"onor"`
	Rolv int64  `json:"rolv"`
	Disc string `json:"disc"`
}

// QItem is a changed subfile row waiting for the READC loop of PRCOPT.
type QItem struct {
	Prd int64  `json:"prd"`
	Opt string `json:"opt"`
}

// State is everything the program keeps between two screens.
type State struct {
	Dev       screenstate.Device `json:"dev"`
	Screen    string             `json:"screen"`
	C1pos     string             `json:"c1pos"`  // C1POS as the last EXFMT returned it
	SvPos     string             `json:"svpos"`  // SVPOS
	PosKey    string             `json:"poskey"` // POSKEY
	Cursor    int                `json:"cursor"` // records PRDMSTL1 has been read past since SETLL
	PageStart int                `json:"pstart"` // cursor at the first row of the loaded page
	Ind34     bool               `json:"ind34"`  // SFLEND
	Msg       string             `json:"msg"`    // MSGLIN
	Queue     []QItem            `json:"queue,omitempty"`
	Mode      string             `json:"mode,omitempty"`
	Orig      *Image             `json:"orig,omitempty"`
}

type pageToken struct {
	PosKey string `json:"k"`
	Start  int    `json:"s"`
}

// ListScreen is the SFLCTL format as written (with FMT01's message line).
type ListScreen struct {
	Message                    string
	C1pos                      string
	PageToken                  string
	Ind31, Ind32, Ind33, Ind34 bool
}

// DetailScreen is the DTLREC format as written.
type DetailScreen struct {
	Mode                              string
	Prd                               int64
	Name                              string
	Sup, Catg                         int64
	Qpu, Pric                         string
	Stck, Onor, Rolv                  int64
	Disc, Supn, Catn, Msg             string
	Message                           string // the message line the client shows (D1MSG or the conflict text)
	Ind40, Ind41                      bool
	Ind51, Ind52, Ind53, Ind54, Ind55 bool
}

// DeleteScreen is the DLTREC format as written.
type DeleteScreen struct {
	Prd     int64
	Name    string
	Conf    string
	Message string
}

// Outcome is what a screen call answers: the screen shown next and its fields.
type Outcome struct {
	Next   string
	State  string
	List   *ListScreen
	Detail *DetailScreen
	Delete *DeleteScreen
}

// RefusedError is a read the display station refused (VALUES); the handler answers it
// with screengrpc.Refused(Refusal, Sealed).
type RefusedError struct {
	Refusal *screenstate.Refusal
	Sealed  string
}

func (e *RefusedError) Error() string { return screenstate.InvalidValueMessage }

func invalid(format string, a ...any) error {
	return domainerr.New(domainerr.InvalidArgument, fmt.Sprintf(format, a...))
}

func wrongScreen(want, have string) error {
	return domainerr.New(domainerr.FailedPrecondition,
		fmt.Sprintf("The program is waiting at format %s, not %s; send the screen_state of the last response to that format's rpc", have, want))
}
