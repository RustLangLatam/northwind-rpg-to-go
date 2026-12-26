package application

// Key is the key that submitted a screen.
type Key string

// The keys of the NW100D display file. Enter is the zero key of the wire enum.
const (
	KeyEnter Key = "ENTER"
	KeyCF03  Key = "CF03"
	KeyCF12  Key = "CF12"
	KeyCF06  Key = "CF06"
)

// Screen names as the contract writes them in `next`.
const (
	NextSflctl = "SFLCTL"
	NextDtlrec = "DTLREC"
	NextDltrec = "DLTREC"
	NextReturn = "return"
)

// The programs NW100R calls.
const (
	ProgramNW520R = "NW520R"
	ProgramNW610R = "NW610R"
)

// Output is what a screen call returns: the screen the program shows next, or the CALL
// it stops at, or the end of the program.
type Output struct {
	Next    string // NextSflctl, NextDtlrec, NextDltrec, NextReturn; empty when Call is set
	Message string // the message line
	Msglin  string // MSGLIN as FMT01 was written (78 characters); set with the control screen
	Lda     string // *LDA as the program leaves it
	State   string // sealed screen_state; empty when the program ended
	Sflctl  *SflctlScreen
	Dtlrec  *DtlrecScreen
	Dltrec  *DltrecScreen
	Call    *Call
}

// SflctlScreen is SFLCTL as written: C1POS and the display indicators.
type SflctlScreen struct {
	C1Pos     string
	PageToken string
	Ind31     bool
	Ind32     bool
	Ind33     bool
	Ind34     bool
}

// DtlrecScreen is DTLREC as written.
type DtlrecScreen struct {
	Mode, Cust, Name, Cont, Titl, Addr, City, Regn, Post, Cnty, Phon, Fax string
	CrDt, ChDt                                                            int64
	ChUs                                                                  string
	Ind40, Ind41, Ind51, Ind53, Ind54, Ind55, Ind56, Ind57                bool
}

// DltrecScreen is DLTREC as written.
type DltrecScreen struct {
	Cust, Name, Conf string
}

// Call is a CALL the program stops at; the client runs the called program's screens.
type Call struct {
	Program string
	Pcust   string // NW520R: PCUST
	Lda     string // NW610R: the *LDA the program leaves for it
}

// Returned is what the called program handed back.
type Returned struct {
	Program string
	Pcust   string
	Lda     string
}

// PageRow is one SFLREC row.
type PageRow struct {
	Opt, Cust, Name, City, Cnty string
}

// PageOut is one page of the subfile.
type PageOut struct {
	Rows          []PageRow
	NextPageToken string
	EndOfList     bool
	Lda           string
}

// KeyIn is a key on FMT01, DTLREC or DLTREC; Fields holds the screen fields by proto name.
type KeyIn struct {
	Key    Key
	Fields map[string]string
	Lda    string
	State  string
}

// SflctlIn is a key on SFLCTL.
type SflctlIn struct {
	Key   Key
	C1Pos string
	Lda   string
	State string
}

// SflrecIn is a page request, or a key with the changed subfile rows.
type SflrecIn struct {
	Key       Key
	Rows      []PageRow
	PageToken string
	Lda       string
	State     string
}

// ResumeIn continues the program after a CALL.
type ResumeIn struct {
	State    string
	Lda      string
	Returned *Returned
}
