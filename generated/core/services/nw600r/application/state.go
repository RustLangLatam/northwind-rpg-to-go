package application

import (
	"strconv"

	"milton_prism/core/services/nw600r/domain"
	"milton_prism/pkg/screenstate"
)

// State is what the program keeps between two screens: the sealed screen_state.
type State struct {
	Order   domain.Order       `json:"o"`
	Screen  string             `json:"s"`           // the format the program waits on; empty once it ended
	Pending string             `json:"c,omitempty"` // the CALL the program is stopped at
	Device  screenstate.Device `json:"d"`
}

// Result is what one key press leaves: the next state, the screen the user sees next and
// the program's fields as that screen shows them.
type Result struct {
	State   State
	Next    string // domain.FormatHeader, domain.FormatLines or domain.NextReturn
	Order   domain.Order
	Call    *domain.Call
	Spooled []domain.Spool
}

// Message is the message line of the screen shown next.
func (r Result) Message() string {
	switch r.Next {
	case domain.FormatHeader:
		return r.Order.H1Msg
	case domain.FormatLines:
		return r.Order.L0Msg
	}
	return ""
}

// keyName is the key as the display station names it.
func keyName(k domain.Key) string {
	switch k {
	case domain.KeyCF03:
		return "CF03"
	case domain.KeyCF12:
		return "CF12"
	case domain.KeyCF04:
		return "CF04"
	case domain.KeyCF10:
		return "CF10"
	}
	return "ENTER"
}

// HeaderValues are the fields of HDRREC as the program writes them, by proto field name.
func HeaderValues(o domain.Order) map[string]string {
	return map[string]string{
		"h1ord": o.H1Ord, "h1cust": o.H1Cust, "h1emp": o.H1Emp, "h1odat": o.H1Odat,
		"h1rdat": o.H1Rdat, "h1shpv": o.H1Shpv, "h1frt": o.H1Frt, "h1cnam": o.H1Cnam,
		"h1enam": o.H1Enam, "h1shpn": o.H1Shpn, "h1snam": o.H1Snam, "h1sadr": o.H1Sadr,
		"h1scty": o.H1Scty, "h1sreg": o.H1Sreg, "h1spst": o.H1Spst, "h1scnt": o.H1Scnt,
		"h1msg": o.H1Msg,
	}
}

// LinesValues are the fields of LINREC as the program writes them, by proto field name.
func LinesValues(o domain.Order) map[string]string {
	m := map[string]string{
		"l0cust": o.L0Cust, "l0cnam": o.L0Cnam, "l0tot": o.L0Tot, "l0frt": o.L0Frt,
		"l0prt": o.L0Prt, "l0msg": o.L0Msg,
	}
	for i, l := range o.Lines {
		n := lineSuffix(i)
		m["lprd"+n], m["lnam"+n], m["lqty"+n] = l.Prd, l.Nam, l.Qty
		m["lprc"+n], m["ldsc"+n], m["lext"+n] = l.Prc, l.Dsc, l.Ext
	}
	return m
}

// lineSuffix is "01" to "10" for line index 0 to 9.
func lineSuffix(i int) string {
	n := strconv.Itoa(i + 1)
	if len(n) < 2 {
		return "0" + n
	}
	return n
}
