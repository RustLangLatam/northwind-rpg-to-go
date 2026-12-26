// Package domain holds the plain types of the NW510R port (employee territories). It
// never imports generated protobuf code: the gRPC handler maps wire messages to these.
package domain

// Sizes and limits taken from the RPG declarations and the DDS.
const (
	// TerritoryType is the CODTBL table code of a territory (MOVE 'TER' WTYPE).
	TerritoryType = "TER"

	EmployeeMin = 1     // PEMP is a 5,0 key: positive employee numbers only
	EmployeeMax = 99999 // PEMP 5,0

	CodeLen    = 10 // S1CODE, A1CODE, WCODE, ETTERR
	DescLen    = 50 // S1DESC
	NameLen    = 40 // H1NAME
	MsgLinLen  = 78 // MSGLIN
	MsgLen     = 50 // one MSG(n) element
	PageSize   = 12 // SFLPAG(0012)
	SubfileMax = 9999

	// NotOnFile is the description of a territory code CODTBL does not know.
	NotOnFile = "*NOT ON FILE"
)

// The formats of NW510D a call can show next.
const (
	ScreenSflctl = "SFLCTL"
	ScreenAddrec = "ADDREC"
	ScreenReturn = "return"
)

// The keys of the display file this program answers.
const (
	KeyEnter = "ENTER"
	KeyCF03  = "CF03"
	KeyCF06  = "CF06"
	KeyCF12  = "CF12"
)

// ERRMSG texts of ADDREC (nw510d.dspf:57-58).
const (
	MsgCodeNotFound    = "Code not found"
	MsgAlreadyAssigned = "Already assigned"
	// MsgPastEnd is the system's answer to a stale page token past the end of the list.
	MsgPastEnd = "Roll up or down past the first or last record"
)

// Messages is the compile-time array MSG (**CTDATA MSG), byte for byte.
var Messages = [6]string{
	"Employee not on file",
	"No territories assigned",
	"Territory removed",
	"Territory added",
	"Unused message",
	"Unused message",
}

// Row is one subfile record SFLREC as the program wrote it.
type Row struct {
	Opt  string
	Code string
	Desc string
}

// Page is one page of the subfile.
type Page struct {
	Rows      []Row
	NextToken string // empty on the last page
	End       bool
}

// Outcome is what one key press leaves on the screen.
type Outcome struct {
	Status string
	Next   string // ScreenSflctl, ScreenAddrec or ScreenReturn
	// Message is the message line text without its padding; MsgLin is MSGLIN as the
	// program wrote it (78 characters).
	Message string
	MsgLin  string

	H1Key  int64
	H1Name string

	// Display indicators of SFLCTL (31 SFLDSP, 32 SFLDSPCTL, 33 SFLCLR, 34 SFLEND).
	SubfileDisplay    bool
	SubfileDisplayCtl bool
	SubfileClear      bool
	SubfileEnd        bool
	// Error indicators of ADDREC (51 code not found, 52 already assigned).
	CodeNotFound    bool
	AlreadyAssigned bool

	A1Code    string
	PageToken string // first page of the subfile as this screen loaded it
	Page      *Page

	ReturnPemp int32
	State      string
	// Loaded is true when the call (re)loaded the subfile: the page and token are new.
	Loaded bool
}
