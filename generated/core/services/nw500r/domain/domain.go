// Package domain holds the NW500R code table types. It imports no generated protobuf code.
package domain

import "strings"

// Field lengths of the RPG source (NW500R, CODTBL and NW500D).
const (
	TypeLen  = 3  // PTYPE, CTTYPE
	CodeLen  = 10 // CTCODE, WCODE, S1CODE, D1CODE
	DescLen  = 60 // CTDESC, D1DESC
	Alt1Len  = 30 // CTALT1, D1ALT1
	Alt2Len  = 10 // CTALT2, D1ALT2
	S1DescLn = 40 // S1DESC
	S1AltLen = 20 // S1ALT
	TitleLen = 30 // C1TITL, D1TITL
	AltHdLen = 20 // C1ALTH
	LabelLen = 16 // D1L1, D1L2
	ModeLen  = 10 // D1MODE
	MsgLinLn = 78 // MSGLIN
	OptLen   = 1  // S1OPT

	// ListMax is the subfile load limit (RRN CABEQ 200); SFLSIZ is 200.
	ListMax = 200
	// PageSize is SFLPAG.
	PageSize = 13
)

// The messages of the **CTDATA MSG table (50 characters each), by RPG index.
const (
	MsgNotFound    = "Code not found"                  // MSG(1)
	MsgChanged     = "Code changed"                    // MSG(2)
	MsgAdded       = "Code added"                      // MSG(3)
	MsgDeleted     = "Code deleted"                    // MSG(4)
	MsgInUse       = "Code is in use"                  // MSG(5), never used by the program
	MsgNoCodes     = "No codes on file for this table" // MSG(6)
	MsgPastEnd     = "Roll up or down past the first or last record"
	ErrMsgExists   = "Code already exists"
	ErrMsgRequired = "Code is required"
	ErrMsgDesc     = "Description required"
	ErrMsgRegion   = "Region code not found"
)

// Code is one CODTBL record (CODTBLR).
type Code struct {
	Type string `json:"t"`
	Code string `json:"c"`
	Desc string `json:"d"`
	Alt1 string `json:"a1"`
	Alt2 string `json:"a2"`
}

// Key is a function key of the display file.
type Key string

// The keys the program tests (indicators 03, 06 and 12) and Enter.
const (
	KeyEnter Key = "ENTER"
	KeyCF03  Key = "CF03"
	KeyCF06  Key = "CF06"
	KeyCF12  Key = "CF12"
)

// Mode is what the program waits for.
type Mode string

// Modes of the stateless program: the list screen, or the detail screen of a change or an add.
const (
	ModeList   Mode = "LIST"
	ModeChange Mode = "CHANGE"
	ModeAdd    Mode = "ADD"
)

// Option is one changed subfile row as READC returns it: the option typed and the code of the row.
type Option struct {
	Opt  string `json:"o"`
	Code string `json:"c"`
}

// Detail holds the D1 fields of the detail screen as the program keeps them.
type Detail struct {
	Code string `json:"c"`
	Desc string `json:"d"`
	Alt1 string `json:"a1"`
	Alt2 string `json:"a2"`
}

// State is what the program keeps between two screens.
type State struct {
	Ptype  string   `json:"p"`
	Mode   Mode     `json:"m"`
	Rows   []Option `json:"r,omitempty"` // READC rows not yet processed
	Orig   *Code    `json:"o,omitempty"` // the record the change screen showed
	D1     Detail   `json:"d"`
	Msglin string   `json:"l,omitempty"` // MSGLIN set while processing the rows
}

// Row is one subfile record (SFLREC) as written.
type Row struct {
	Opt  string `json:"o"`
	Code string `json:"c"`
	Desc string `json:"d"`
	Alt  string `json:"a"`
}

// Headings are what the program derives from PTYPE at its start.
type Headings struct {
	Title   string // C1TITL, D1TITL
	Type    string // C1TYPE
	AltHead string // C1ALTH
	L1      string // D1L1
	L2      string // D1L2
	Ind61   bool   // ND on the first extra field
	Ind62   bool   // ND on the second extra field
}

// Next names what the user sees after a key.
type Next string

// Values of Screen.Next.
const (
	NextList   Next = "SFLCTL"
	NextDetail Next = "DTLREC"
	NextReturn Next = "return"
)

// ListView is the SFLCTL control record and its subfile as the program wrote them.
type ListView struct {
	Headings Headings
	Rows     []Row
}

// DetailView is the DTLREC record as the program wrote it.
type DetailView struct {
	Headings Headings
	Mode     string
	D1       Detail
	Ind51    bool
	Ind55    bool
	Ind56    bool
	Ind58    bool
}

// ErrMsg returns the ERRMSG text the display station shows: the first active
// indicator in descriptor order (D1CODE 55, 56, D1DESC 51, D1ALT2 58).
func (d DetailView) ErrMsg() string {
	switch {
	case d.Ind55:
		return ErrMsgExists
	case d.Ind56:
		return ErrMsgRequired
	case d.Ind51:
		return ErrMsgDesc
	case d.Ind58:
		return ErrMsgRegion
	}
	return ""
}

// Screen is the result of one key press.
type Screen struct {
	Next    Next
	Msglin  string // MSGLIN of FMT01 (trimmed)
	Message string // other message line text (ERRMSG excluded), e.g. the conflict message
	List    *ListView
	Detail  *DetailView
	State   State
}

// Blank reports an RPG test against *BLANKS.
func Blank(s string) bool { return strings.TrimRight(s, " ") == "" }
