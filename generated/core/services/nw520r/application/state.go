package application

import (
	"milton_prism/core/services/nw520r/domain"
	"milton_prism/pkg/screenstate"
)

// KindState and KindPage tell a sealed screen_state from a sealed page token: both are
// sealed with the same key, so a token must never open as a state or the reverse.
const (
	KindState = "state"
	KindPage  = "page"
)

// State is what the RPG program keeps in its static fields between two screens, plus the
// display station's buffers. The client holds it sealed (pkg/screenstate).
type State struct {
	Kind string `json:"kind"`
	// PCust is H1KEY, the customer the program was called with (5 characters).
	PCust string `json:"pcust"`
	// H1Name is H1NAME (40 characters), set once at the start of the program.
	H1Name string `json:"h1name"`
	// Screen is the format the program waits on: SFLCTL or ADDREC.
	Screen string `json:"screen"`
	// LastDesc is S1DESC (50 characters) as the last subfile load left it; Desc0 is
	// S1DESC as it stood when the load that built the displayed subfile began. MOVEL of
	// a shorter literal into S1DESC keeps the tail of the previous value (see loadSubfile).
	LastDesc string `json:"lastdesc"`
	Desc0    string `json:"desc0"`
	// Device holds the display station's buffers (written values, latest reads, changed rows).
	Device screenstate.Device `json:"device"`
}

// PageToken positions one page of the subfile. Seed is S1DESC at the start of the load
// the subfile came from, so a page read again shows what the first load showed.
type PageToken struct {
	Kind   string `json:"kind"`
	PCust  string `json:"pcust"`
	Offset int    `json:"offset"`
	Seed   string `json:"seed"`
}

// Output is what one key press leaves on the screen.
type Output struct {
	State   State
	Screen  string // domain.ScreenSflctl, ScreenAddrec or ScreenReturn
	Message string // the message line: MSGLIN of FMT01, or the ERRMSG of ADDREC
	MsgLin  string // MSGLIN as written (78 characters)
	Sfl     domain.SubfileView
	Add     domain.AddView
	// ReturnPCust is PCUST as the program hands it back, set with ScreenReturn.
	ReturnPCust string
}

// Token returns the page token of the first page of the subfile this output shows.
func (o Output) Token() PageToken {
	return PageToken{Kind: KindPage, PCust: o.State.PCust, Offset: 0, Seed: o.State.Desc0}
}
