package domain

import (
	"fmt"
	"strings"
	"time"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/pkg/rpgops"
)

// Field lengths of CUSMST and of the NW100D screen fields, in characters.
const (
	LenCust   = 5
	LenName   = 40
	LenCont   = 30
	LenTitl   = 30
	LenAddr   = 60
	LenCity   = 15
	LenRegn   = 15
	LenPost   = 10
	LenCnty   = 15
	LenPhon   = 24
	LenFax    = 24
	LenUser   = 10
	LenPos    = 20
	LenMsglin = 78
	LenMsg    = 50
)

// SflSize is SFLSIZ of SFLCTL and SflPage its SFLPAG.
const (
	SflSize = 500
	SflPage = 13
)

// Customer is one CUSMST record. Character fields are held without trailing blanks
// (a fixed field compares equal under blank padding); CrDt and ChDt are NUMERIC(6,0).
type Customer struct {
	Cust, Name, Cont, Titl, Addr, City, Regn, Post, Cnty, Phon, Fax, Stat string
	CrDt, ChDt                                                            cobolnum.Dec
	ChUs                                                                  string
}

// DatePic is the picture of CMCRDT, CMCHDT, D1CRDT and D1CHDT (6,0).
func DatePic() cobolnum.Pic {
	p, err := rpgops.NewPic(6, 0)
	if err != nil {
		panic("domain: the 6,0 picture is valid: " + err.Error())
	}
	return p
}

// ZeroDate is a 6,0 field holding zero.
func ZeroDate() cobolnum.Dec { return DatePic().Zero() }

// ParseDate reads a 6,0 field from plain decimal text.
func ParseDate(s string) (cobolnum.Dec, error) {
	d, _, err := DatePic().ParseDec(s, cobolnum.Truncation)
	return d, err
}

// PORT-NOTE: [UDATE is MMDDYY because the control specification says DATEDIT(*MDY)] The program moves
// UDATE into 6,0 date fields that its files document as MMDDYY (nw100r.rpgle:20, cusmst.pf); the century
// is dropped as in the original. The format of UDATE under DATEDIT is assumed from the ILE RPG
// Reference, unverified on a host.
// Udate is UDATE under H DATEDIT(*MDY), MMDDYY, moved into a 6,0 field (MOVE UDATE CMCHDT):
// the century is dropped, so 1 January 2000 is 010100, stored as 10100.
func Udate(t time.Time) (cobolnum.Dec, error) {
	src, err := rpgops.NewNumeric(6, 0, fmt.Sprintf("%02d%02d%02d", int(t.Month()), t.Day(), t.Year()%100))
	if err != nil {
		return cobolnum.Dec{}, err
	}
	dst, err := rpgops.NewNumeric(6, 0, "0")
	if err != nil {
		return cobolnum.Dec{}, err
	}
	return rpgops.MoveNN(dst, src, false).Dec()
}

// IsBlank is the test of IFEQ *BLANKS.
func IsBlank(s string) bool { return strings.TrimRight(s, " ") == "" }

// SameText compares two character fields under blank padding.
func SameText(a, b string) bool { return strings.TrimRight(a, " ") == strings.TrimRight(b, " ") }

// Same reports whether two records hold the same column values.
func (c Customer) Same(o Customer) bool {
	return SameText(c.Cust, o.Cust) && SameText(c.Name, o.Name) && SameText(c.Cont, o.Cont) &&
		SameText(c.Titl, o.Titl) && SameText(c.Addr, o.Addr) && SameText(c.City, o.City) &&
		SameText(c.Regn, o.Regn) && SameText(c.Post, o.Post) && SameText(c.Cnty, o.Cnty) &&
		SameText(c.Phon, o.Phon) && SameText(c.Fax, o.Fax) && SameText(c.Stat, o.Stat) &&
		c.CrDt.Cmp(o.CrDt) == 0 && c.ChDt.Cmp(o.ChDt) == 0 && SameText(c.ChUs, o.ChUs)
}

// PORT-NOTE: [Indicators 40 to 57 are static and outlive the screen that set them] RPG indicators keep
// their value until the program sets them off. ADDREC left with F12 after a blank key leaves 56 on, and
// the next DTLREC written, a change screen, shows "Customer no. required" (nw100r.rpgle:152-154, 124-125).
// The port keeps them in the sealed state and writes each DTLREC with them as they stand.
// Indicators are the program's static indicators that survive from one screen to the next.
// 50 is the general error indicator; 51 to 57 are the field errors (ERRMSG in the DDS);
// 40 protects the key field and 41 every input field of DTLREC.
type Indicators struct {
	Protectkey bool `json:"i40,omitempty"` // 40
	Protectall bool `json:"i41,omitempty"` // 41
	Error      bool `json:"i50,omitempty"` // 50
	NameReq    bool `json:"i51,omitempty"` // 51
	CntyReq    bool `json:"i53,omitempty"` // 53
	PhonBad    bool `json:"i54,omitempty"` // 54
	CustExists bool `json:"i55,omitempty"` // 55
	CustReq    bool `json:"i56,omitempty"` // 56
	FaxBad     bool `json:"i57,omitempty"` // 57
}

// PORT-NOTE: [With several ERRMSG indicators on, the first field's message shows] The DDS gives each
// field its own ERRMSG; which message the display shows when several are on is not in the source, so
// the message of the first field in DDS order is used. unverified against a recorded session.
// ErrMsg is the ERRMSG text of the first field, in DDS order, whose error indicator is on.
func (i Indicators) ErrMsg() string {
	switch {
	case i.CustExists:
		return "Customer already exists"
	case i.CustReq:
		return "Customer no. required"
	case i.NameReq:
		return "Company name required"
	case i.CntyReq:
		return "Country is required"
	case i.PhonBad:
		return "Phone has bad chars"
	case i.FaxBad:
		return "Fax has bad chars"
	}
	return ""
}

// Valid is the constant VALID of the phone and fax checks.
const Valid = "0123456789()-. "

// PORT-NOTE: [CHECK sets 54 and 57 when a character is outside VALID] The resulting indicator of CHECK
// (nw100r.rpgle:240, 242, RESULT_EQ per the contract) is on when the comparator holds a character the
// base string lacks; the base includes the blank, so the padding of a 24-character field never counts.
// badChars is CHECK: it reports whether the comparator holds a character the base lacks.
func badChars(s string) bool {
	for _, r := range s {
		if !strings.ContainsRune(Valid, r) {
			return true
		}
	}
	return false
}

// EdtChk is EDTCHK: it clears 50, 51, 53, 54 and 57, then sets them from the screen fields.
func (i *Indicators) EdtChk(name, cnty, phon, fax string) {
	i.Error, i.NameReq, i.CntyReq, i.PhonBad, i.FaxBad = false, false, false, false, false
	if IsBlank(name) {
		i.Error, i.NameReq = true, true
	}
	if IsBlank(cnty) {
		i.Error, i.CntyReq = true, true
	}
	i.PhonBad = badChars(phon)
	if i.PhonBad {
		i.Error = true
	}
	i.FaxBad = badChars(fax)
	if i.FaxBad {
		i.Error = true
	}
}

// msgTable is the **CTDATA MSG array, 50 characters an element.
var msgTable = [8]string{
	"Customer not found",
	"Customer changed",
	"Customer added",
	"Customer deleted",
	"Customer has open orders - not deleted",
	"No customers found",
	"Record in use by another user",
	"Unexpected error - call I.S. dept x4357",
}

// Msg is MSG(n), n from 1 to 8, as a 50-character field.
func Msg(n int) rpgops.Char {
	c, err := rpgops.NewChar(LenMsg, msgTable[n-1])
	if err != nil {
		panic("domain: the message table is ASCII: " + err.Error())
	}
	return c
}

// BlankMsglin is MSGLIN after MOVE *BLANKS.
func BlankMsglin() rpgops.Char {
	c, err := rpgops.NewChar(LenMsglin, "")
	if err != nil {
		panic("domain: a blank MSGLIN is valid: " + err.Error())
	}
	return c
}

// MoveMsg is MOVEL MSG(n) MSGLIN.
func MoveMsg(msglin rpgops.Char, n int) rpgops.Char { return rpgops.MovelCC(msglin, Msg(n), false) }

// Poskey is POSKEY: MOVEL C1POS into 40 blanks. Db2 compares a CHAR(40) key under blank
// padding, so the 20 characters of C1POS are the whole key.
func Poskey(c1pos string) string {
	r := []rune(strings.TrimRight(c1pos, " "))
	if len(r) > LenPos {
		r = r[:LenPos]
	}
	return string(r)
}

// LenLda is the length of the local data area, LenCust of LDCUST (its first five characters).
const LenLda = 1024

// PadLda is the 1024-character, blank-padded *LDA; text that is not single-byte
// characters, or longer than the area, is ErrInvalidLda.
func PadLda(lda string) (string, error) {
	if len([]rune(lda)) > LenLda {
		return "", ErrInvalidLda()
	}
	c, err := rpgops.NewChar(LenLda, lda)
	if err != nil {
		return "", ErrInvalidLda()
	}
	return c.String(), nil
}

// LdaWithCust is MOVEL S1CUST LDCUST followed by OUT LDA: the area keeps what it held
// after its fifth character.
func LdaWithCust(lda, cust string) (string, error) {
	area, err := rpgops.NewChar(LenLda, lda)
	if err != nil {
		return "", ErrInvalidLda()
	}
	key, err := rpgops.NewChar(LenCust, cust)
	if err != nil {
		return "", ErrInvalidLda()
	}
	return rpgops.MovelCC(area, key, false).String(), nil
}

// User turns the caller's identity into the 10-character user profile name of the
// PSDS (@USER): upper case, the characters of a profile name only.
func User(subject string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(subject) {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '#', r == '$', r == '@', r == '_':
			b.WriteRune(r)
		}
		if b.Len() == LenUser {
			break
		}
	}
	return b.String()
}
