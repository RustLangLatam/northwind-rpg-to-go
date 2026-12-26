// Package domain holds the program's field sizes, its compile-time message table and
// the plain types the application layer works with. It imports no generated code.
package domain

import (
	"fmt"

	"milton_prism/pkg/rpgops"
)

// Field lengths of the RPG program (qrpglesrc/nw520r.rpgle and qddssrc/nw520d.dspf).
const (
	CustomerLen = 5  // PCUST 5A, CUSDEM.CDCUST 5A
	CodeLen     = 10 // CTCODE 10A, CDTYPE 10A, S1CODE 10A, A1CODE 10A
	OptLen      = 1  // S1OPT 1A
	DescLen     = 50 // S1DESC 50A
	NameLen     = 40 // H1NAME 40A, CMNAME 40A
	MsgLinLen   = 78 // MSGLIN 78A
	MsgLen      = 50 // MSG 50A DIM(6)
	TableLen    = 3  // CTTYPE 3A

	// SubfileSize is SFLSIZ(0100); PageSize is SFLPAG(0012).
	SubfileSize = 100
	PageSize    = 12

	// TypeDemographic is the literal 'DEM' moved into WTYPE.
	TypeDemographic = "DEM"
	// NotOnFile is the literal moved into S1DESC when the code table has no row.
	NotOnFile = "*NOT ON FILE"
	// OptRemove is the subfile option '4' (Remove).
	OptRemove = "4"
)

// Screens: the record formats a response can name as `next`.
const (
	ScreenSflctl = "SFLCTL"
	ScreenAddrec = "ADDREC"
	ScreenReturn = "return"
)

// Formats of the display file NW520D.
const (
	FormatSflrec = "SFLREC"
	FormatSflctl = "SFLCTL"
	FormatFmt01  = "FMT01"
	FormatAddrec = "ADDREC"
)

// Text of the system messages the display station shows.
const (
	MsgCodeNotFound    = "Code not found"   // ERRMSG of A1CODE, indicator 51
	MsgAlreadyAssigned = "Already assigned" // ERRMSG of A1CODE, indicator 52
	MsgRollPastEnd     = "Roll up or down past the first or last record."
)

// msgTable is the compile-time array MSG (**CTDATA MSG, 50 characters each, six rows).
var msgTable = [6]string{
	"Employee not on file",
	"No territories assigned",
	"Type removed",
	"Type added",
	"Unused message",
	"Unused message",
}

// Msg returns MSG(i) for i 1..6 as the 50-character array element.
func Msg(i int) (rpgops.Char, error) {
	if i < 1 || i > len(msgTable) {
		return rpgops.Char{}, fmt.Errorf("domain: MSG(%d) is outside 1..%d", i, len(msgTable))
	}
	return rpgops.NewChar(MsgLen, msgTable[i-1])
}

// Key is the key that submitted a screen.
type Key int

// The keys of the key enum.
const (
	KeyEnter Key = iota
	KeyCF03
	KeyCF12
	KeyCF06
)

// SubfileRow is one SFLREC record: S1OPT, S1CODE and S1DESC, at their field lengths.
type SubfileRow struct {
	Opt  string
	Code string
	Desc string
}

// SubfileView is one SFLCTL output: the header fields and the display indicators.
type SubfileView struct {
	H1Key  string
	H1Name string
	// SubfileDisplay is indicator 31 (SFLDSP), SubfileDisplayControl 32 (SFLDSPCTL),
	// SubfileClear 33 (SFLCLR) and SubfileEnd 34 (SFLEND).
	SubfileDisplay        bool
	SubfileDisplayControl bool
	SubfileClear          bool
	SubfileEnd            bool
}

// AddView is one ADDREC output. CodeNotFound is indicator 51 and AlreadyAssigned 52.
type AddView struct {
	A1Code          string
	CodeNotFound    bool
	AlreadyAssigned bool
}

// Page is one page of the subfile as the control format shows it.
type Page struct {
	Rows       []SubfileRow
	NextOffset int // first row of the next page; meaningful when !End
	End        bool
	Message    string
}
