// Package application holds NW300R's program logic: the subroutines LODSFL, PRCOPT,
// CHGREC, ADDREC, DLTSUP, DSPREC and EDTCHK, run one key press at a time.
package application

import (
	"milton_prism/core/services/nw300r/domain"
	"milton_prism/pkg/screenstate"
)

// Key is the key that submitted a screen.
type Key string

// Keys of the display file (Enter, CF03, CF12, CF06).
const (
	KeyEnter Key = "ENTER"
	KeyCF03  Key = "CF03"
	KeyCF12  Key = "CF12"
	KeyCF06  Key = "CF06"
)

// Screens the program can show; ScreenReturn is the end of the program.
const (
	ScreenSflctl = "SFLCTL"
	ScreenDtlrec = "DTLREC"
	ScreenDltrec = "DLTREC"
	ScreenFmt01  = "FMT01"
	ScreenSflrec = "SFLREC"
	ScreenReturn = "return"
)

// Modes of DTLREC (D1MODE), and who called the detail screen.
const (
	modeChange  = "CHANGE"
	modeAdd     = "ADD"
	modeDisplay = "DISPLAY"
	modeDelete  = "DELETE"
	originOpt   = "OPT"
	originAdd   = "ADD"
)

// Pending is a changed subfile row the READC loop of PRCOPT has not read yet: the option
// and the supplier number of the row as the page showed it.
type Pending struct {
	Opt string `json:"o"`
	Sup string `json:"s"`
}

// Image is the JSON form of a record, kept in the state as the image the screen showed.
type Image struct {
	Sup  string `json:"u"`
	Name string `json:"n,omitempty"`
	Cont string `json:"c,omitempty"`
	Titl string `json:"t,omitempty"`
	Addr string `json:"a,omitempty"`
	City string `json:"y,omitempty"`
	Regn string `json:"r,omitempty"`
	Post string `json:"p,omitempty"`
	Cnty string `json:"k,omitempty"`
	Phon string `json:"h,omitempty"`
	Fax  string `json:"f,omitempty"`
	Home string `json:"m,omitempty"`
	Stat string `json:"s,omitempty"`
}

func imageOf(s domain.Supplier) Image {
	return Image{Sup: s.Sup.Plain(), Name: s.Name, Cont: s.Cont, Titl: s.Titl, Addr: s.Addr, City: s.City,
		Regn: s.Regn, Post: s.Post, Cnty: s.Cnty, Phon: s.Phon, Fax: s.Fax, Home: s.Home, Stat: s.Stat}
}

func (i Image) supplier() (domain.Supplier, error) {
	sup, err := domain.SupFromText(i.Sup)
	if err != nil {
		return domain.Supplier{}, err
	}
	return domain.Supplier{Sup: sup, Name: i.Name, Cont: i.Cont, Titl: i.Titl, Addr: i.Addr, City: i.City,
		Regn: i.Regn, Post: i.Post, Cnty: i.Cnty, Phon: i.Phon, Fax: i.Fax, Home: i.Home, Stat: i.Stat}, nil
}

// State is what the RPG program keeps in its fields between two screens. It is sealed
// by the handler (screenstate.Seal) and comes back unchanged with the next call.
type State struct {
	Device  screenstate.Device `json:"dev"`
	Screen  string             `json:"scr,omitempty"`   // the format the user is looking at
	SvPos   string             `json:"svpos,omitempty"` // SVPOS: the C1POS the subfile was loaded with
	C1pos   string             `json:"c1pos,omitempty"` // C1POS as the last read of SFLCTL left it
	Msglin  string             `json:"msg,omitempty"`   // MSGLIN, without trailing blanks
	Origin  string             `json:"org,omitempty"`   // originOpt or originAdd
	Mode    string             `json:"mode,omitempty"`  // D1MODE
	Ind40   bool               `json:"i40,omitempty"`
	Ind41   bool               `json:"i41,omitempty"`
	Rec     *Image             `json:"rec,omitempty"` // the record as the screen showed it (nil when adding)
	Wsup    string             `json:"wsup,omitempty"`
	Pending []Pending          `json:"pend,omitempty"`
}

// SflView is the SFLCTL output: C1POS, the position the page token carries and the
// display indicators 31 to 34.
type SflView struct {
	C1pos                      string
	Pos                        string
	Ind31, Ind32, Ind33, Ind34 bool
}

// DtlView is the DTLREC output.
type DtlView struct {
	Mode                                     string
	Rec                                      domain.Supplier
	Ind40, Ind41, Ind51, Ind53, Ind54, Ind57 bool
}

// DltView is the DLTREC output.
type DltView struct {
	Sup  string
	Name string
	Conf string
}

// Page is one page of the subfile.
type Page struct {
	Rows       []domain.ListEntry
	Offset     int
	NextOffset int // 0 on the last page
	End        bool
	Message    string
}

// Outcome is what one key press produced: the new state and the screen to show next.
type Outcome struct {
	State   State
	Next    string
	Message string // the message line of the screen shown next
	Sfl     *SflView
	Dtl     *DtlView
	Dlt     *DltView
	Page    *Page
}

// PageToken is the position of a page: the SETLL key and the first row of the page.
type PageToken struct {
	Pos    string `json:"p"`
	Offset int    `json:"o"`
}

// DtlInput is the DTLREC input fields of a request.
type DtlInput struct {
	Name, Cont, Titl, Addr, City, Regn, Post, Cnty, Phon, Fax, Home string
}
