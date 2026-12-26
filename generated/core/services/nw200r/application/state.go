package application

import (
	"strings"

	"milton_prism/core/services/nw200r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/rpgops"
	"milton_prism/pkg/screenstate"
)

// Keys of the display file as the handlers pass them.
const (
	KeyEnter  = "ENTER"
	KeyCF03   = "CF03"
	KeyCF12   = "CF12"
	KeyRollup = "ROLLUP"
	KeyCF06   = "CF06"
)

// Names of the record formats (the value of `next`).
const (
	FmtSflctl = "SFLCTL"
	FmtDtlrec = "DTLREC"
	FmtDltrec = "DLTREC"
	FmtNotrec = "NOTREC"
	FmtSflrec = "SFLREC"
	NextEnd   = "return"
)

// Continuations: what the program does after the READ half of an EXFMT.
const (
	resMain = "MAIN" // after EXFMT SFLCTL
	resChg1 = "CHG1" // CHGEMP: after EXFMT DTLREC
	resAdd1 = "ADD1" // ADDEMP: after EXFMT DTLREC
	resDsp1 = "DSP1" // DSPEMP: after EXFMT DTLREC
	resDlt1 = "DLT1" // DLTEMP: after EXFMT DLTREC
	resNot1 = "NOT1" // NOTES: after EXFMT NOTREC
	resCall = "CALL" // TERR: after CALL 'NW510R'
)

// Who a finished subroutine returns to.
const (
	retAdd = "ADD" // the CF06 path: EXSR ADDEMP, EXSR NEWPOS, GOTO MAIN
	retPrc = "PRC" // the READC loop of PRCOPT
)

// inds are the program's indicators that live between two calls, one named value each
// (no *IN array). The numbers are those of the contract's RPG INDICATOR list.
type inds struct {
	SubfileDisplay    bool `json:"sfldsp,omitempty"`    // 31 SFLDSP
	SubfileDisplayCtl bool `json:"sfldspctl,omitempty"` // 32 SFLDSPCTL
	SubfileClear      bool `json:"sflclr,omitempty"`    // 33 SFLCLR
	SubfileEnd        bool `json:"sflend,omitempty"`    // 34 SFLEND, tested by ROLLUP
	KeyProtected      bool `json:"keyprot,omitempty"`   // 40 D1EMP DSPATR(PR)
	AllProtected      bool `json:"allprot,omitempty"`   // 41 every D1 field DSPATR(PR)
	InputError        bool `json:"error,omitempty"`     // 50 EDTEMP found an error
	EmpHighlight      bool `json:"emphi,omitempty"`     // 51 D1EMP RI PC
	LnamHighlight     bool `json:"lnamhi,omitempty"`    // 52 D1LNAM RI PC
	FnamHighlight     bool `json:"fnamhi,omitempty"`    // 53 D1FNAM RI PC
	BirthHighlight    bool `json:"birthhi,omitempty"`   // 56 D1BDAT RI PC
	HireHighlight     bool `json:"hirehi,omitempty"`    // 57 D1HDAT RI PC
	RptoHighlight     bool `json:"rptohi,omitempty"`    // 58 D1RPTO RI PC
	DateInvalid       bool `json:"datebad,omitempty"`   // 59 DATCHK: the date is bad
}

type pageRow struct {
	Emp  string `json:"e"`
	Lnam string `json:"l"`
	Fnam string `json:"f"`
	Titl string `json:"t"`
}

type pend struct {
	Opt string `json:"o"`
	Emp string `json:"e"`
}

// image is the EMPMST record as CHAIN read it (the image the screen showed), text only.
type image struct {
	Emp, Lnam, Fnam, Titl, Crts, BDat, HDat, Addr, City, Regn, Post, Cnty, Hphn, Ext, RptTo, Stat string
}

// state is the program's static storage between two screens. It is sealed into
// screen_state: the client holds it, so everything in it is validated on use.
type state struct {
	Dev     screenstate.Device `json:"dev"`
	Screen  string             `json:"screen"`
	Resume  string             `json:"resume"`
	Ret     string             `json:"ret,omitempty"`
	Ind     inds               `json:"ind"`
	C1Pos   string             `json:"c1pos"`
	SvPos   string             `json:"svpos"`
	Pos     string             `json:"pos"` // the SETLL position of EMPMST1
	Off     int                `json:"off"` // records consumed from Pos
	Start   int                `json:"start"`
	Page    []pageRow          `json:"page,omitempty"`
	MsgLin  string             `json:"msglin"` // 78 characters
	D1Mode  string             `json:"d1mode"` // 10 characters
	D1      map[string]string  `json:"d1,omitempty"`
	D2Emp   string             `json:"d2emp,omitempty"`
	D2Name  string             `json:"d2name,omitempty"`
	D2Conf  string             `json:"d2conf,omitempty"`
	N0Name  string             `json:"n0name,omitempty"`
	Nte     []string           `json:"nte,omitempty"`
	XLnam   string             `json:"xlnam,omitempty"` // XEMLNAM, the EMPMST2 buffer
	Wemp    string             `json:"wemp,omitempty"`
	Pending []pend             `json:"pending,omitempty"`
	Img     *image             `json:"img,omitempty"`
}

func rtrim(s string) string { return strings.TrimRight(s, " ") }

func isBlank(s string) bool { return strings.Trim(s, " ") == "" }

func (im image) employee() (domain.Employee, error) {
	var e domain.Employee
	var err error
	if e.Emp, err = domain.Dec(domain.PicEmp, im.Emp); err != nil {
		return e, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid", err)
	}
	if e.BDat, err = domain.Dec(domain.PicDate, im.BDat); err != nil {
		return e, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid", err)
	}
	if e.HDat, err = domain.Dec(domain.PicDate, im.HDat); err != nil {
		return e, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid", err)
	}
	if e.RptTo, err = domain.Dec(domain.PicEmp, im.RptTo); err != nil {
		return e, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not valid", err)
	}
	e.Lnam, e.Fnam, e.Titl, e.Crts, e.Addr = im.Lnam, im.Fnam, im.Titl, im.Crts, im.Addr
	e.City, e.Regn, e.Post, e.Cnty, e.Hphn, e.Ext, e.Stat = im.City, im.Regn, im.Post, im.Cnty, im.Hphn, im.Ext, im.Stat
	return e, nil
}

func imageOf(e domain.Employee) image {
	return image{Emp: e.Emp.Plain(), Lnam: rtrim(e.Lnam), Fnam: rtrim(e.Fnam), Titl: rtrim(e.Titl), Crts: rtrim(e.Crts),
		BDat: e.BDat.Plain(), HDat: e.HDat.Plain(), Addr: rtrim(e.Addr), City: rtrim(e.City), Regn: rtrim(e.Regn),
		Post: rtrim(e.Post), Cnty: rtrim(e.Cnty), Hphn: rtrim(e.Hphn), Ext: rtrim(e.Ext), RptTo: e.RptTo.Plain(), Stat: rtrim(e.Stat)}
}

// trimmed returns e with every character field right-trimmed (CHAR compares ignore
// trailing blanks, and the sealed image stays small).
func trimmed(e domain.Employee) domain.Employee {
	e.Lnam, e.Fnam, e.Titl, e.Crts, e.Addr = rtrim(e.Lnam), rtrim(e.Fnam), rtrim(e.Titl), rtrim(e.Crts), rtrim(e.Addr)
	e.City, e.Regn, e.Post, e.Cnty, e.Hphn, e.Ext, e.Stat = rtrim(e.City), rtrim(e.Regn), rtrim(e.Post), rtrim(e.Cnty), rtrim(e.Hphn), rtrim(e.Ext), rtrim(e.Stat)
	return e
}

// movel is MOVEL without the P extender into a character field of the given width:
// the source is moved left-justified and the rest of the field keeps its value.
func movel(width int, cur, src string) (string, error) {
	res, err := rpgops.NewChar(width, cur)
	if err != nil {
		return "", domainerr.Wrap(domainerr.Internal, "field assignment failed", err)
	}
	f2, err := rpgops.NewChar(len(src), src)
	if err != nil {
		return "", domainerr.Wrap(domainerr.Internal, "field assignment failed", err)
	}
	return rpgops.MovelCC(res, f2, false).String(), nil
}

// blank is a character field of the given width holding *BLANKS.
func blank(width int) string {
	c, err := rpgops.NewChar(width, "")
	if err != nil {
		return ""
	}
	return c.String()
}
