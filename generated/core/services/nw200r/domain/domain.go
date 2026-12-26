// Package domain holds the NW200R employee-master types and the pure rules of the
// program (DATCHK, the MMDDYYYY/YYYYMMDD overlays, the message table). It imports no
// transport and no generated protobuf code.
package domain

import (
	"fmt"
	"strconv"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/rpgops"
)

// Field widths of the file records (DDS).
const (
	LenLnam = 20
	LenFnam = 10
	LenTitl = 30
	LenCrts = 25
	LenAddr = 60
	LenCity = 15
	LenRegn = 15
	LenPost = 10
	LenCnty = 15
	LenHphn = 24
	LenExt  = 4
	LenStat = 1
	LenNote = 60
)

// PageSize is SFLPAG/SFLSIZ of SFLCTL: the DO 12 of LODPAG.
const PageSize = 12

// NoteLines is the DIM(10) of the NTE array: only 10 note lines are kept.
const NoteLines = 10

// Employee is the EMPMST record (EMPMSTR). Numeric fields are cobolnum decimals of
// the DDS picture: EMEMP# and EMRPTO 5,0; EMBDAT and EMHDAT 8,0 (YYYYMMDD).
type Employee struct {
	Emp   cobolnum.Dec
	Lnam  string
	Fnam  string
	Titl  string
	Crts  string
	BDat  cobolnum.Dec
	HDat  cobolnum.Dec
	Addr  string
	City  string
	Regn  string
	Post  string
	Cnty  string
	Hphn  string
	Ext   string
	RptTo cobolnum.Dec
	Stat  string
}

// ListRow is one subfile row as LODPAG builds it from EMPMST1.
type ListRow struct {
	Emp  cobolnum.Dec
	Lnam string
	Fnam string
	Titl string
}

// Note is one EMPNOT line: ENSEQ (3,0) and ENTEXT.
type Note struct {
	Seq  cobolnum.Dec
	Text string
}

// The pictures of the program's numeric fields.
var (
	PicEmp  = pic(5) // EMEMP#, D1EMP, D1RPTO, WEMP, WRPT, S1EMP, PEMP
	PicDate = pic(8) // EMBDAT, EMHDAT, D1BDAT, D1HDAT, WMDY, WYMD
	PicSeq  = pic(3) // ENSEQ, X
	picMM   = pic(2) // WMM, WM2, WDD, WD2, WR
	picYYYY = pic(4) // WYYYY, WY4, WQ
)

func pic(digits int) cobolnum.Pic {
	return cobolnum.Pic{Digits: digits, Scale: 0, Signed: true}
}

// Dec stores the plain decimal text s into a field of picture p.
func Dec(p cobolnum.Pic, s string) (cobolnum.Dec, error) {
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		return cobolnum.Dec{}, fmt.Errorf("decimal %q: %w", s, err)
	}
	return d, nil
}

// Int64 returns the integer value of a decimal field with no decimals.
func Int64(d cobolnum.Dec) (int64, error) {
	return strconv.ParseInt(d.Plain(), 10, 64)
}

// Messages of the MSG array (**CTDATA MSG), 50 characters each, 1-based.
var messages = [10]string{
	"Employee not found",
	"Employee changed",
	"Employee number already used",
	"Employee added",
	"Employee deleted",
	"No employees found",
	"No more records",
	"Notes saved",
	"Name is required",
	"Date is not valid (MMDDYYYY)",
}

// Msg returns MSG(n) (1..10) as the program holds it: 50 characters, blank padded.
func Msg(n int) string {
	if n < 1 || n > len(messages) {
		return ""
	}
	c, err := rpgops.NewChar(50, messages[n-1])
	if err != nil {
		return ""
	}
	return c.String()
}

// days is the CTDATA array DAYS (DIM(12), 2 digits per entry).
var days = [12]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

// hostZoned is the zoned image of d as the host stores it: positive values carry the
// zone F in the last byte (cobolnum writes C), negative ones D.
func hostZoned(d cobolnum.Dec) []byte {
	b := d.Zoned(cobolnum.EBCDIC)
	if last := len(b) - 1; last >= 0 && b[last]&0xF0 == 0xC0 {
		b[last] |= 0xF0
	}
	return b
}

// split cuts the zoned image of an 8-digit field into the overlay pieces of the given
// widths (the from-to ranges of the DS subfields).
func split(d cobolnum.Dec, widths ...int) ([]cobolnum.Dec, error) {
	img := hostZoned(d)
	out := make([]cobolnum.Dec, 0, len(widths))
	at := 0
	for _, w := range widths {
		p, err := rpgops.NewPic(w, 0)
		if err != nil {
			return nil, err
		}
		v, err := p.UnpackZoned(img[at:at+w], cobolnum.EBCDIC)
		if err != nil {
			return nil, domainerr.Wrap(domainerr.Internal, "employee date is not valid decimal data", err)
		}
		out = append(out, v)
		at += w
	}
	return out, nil
}

// join builds the 8-digit field whose overlay pieces are parts (each part is stored
// into its subfield first, as Z-ADD does, then the DS is read as the whole field).
func join(parts ...cobolnum.Dec) (cobolnum.Dec, error) {
	var img []byte
	for i, p := range parts {
		b := hostZoned(p)
		if i < len(parts)-1 { // only the last byte of the DS field carries the sign
			b[len(b)-1] |= 0xF0
		}
		img = append(img, b...)
	}
	d, err := PicDate.UnpackZoned(img, cobolnum.EBCDIC)
	if err != nil {
		return cobolnum.Dec{}, domainerr.Wrap(domainerr.Internal, "employee date is not valid decimal data", err)
	}
	return d, nil
}

// FileToScreenDate is the date half of MOVSCR: YYYYMMDD (WYMD overlay WY4, WM2, WD2)
// to MMDDYYYY (WMDY overlay WMM, WDD, WYYYY).
func FileToScreenDate(ymd cobolnum.Dec) (cobolnum.Dec, error) {
	p, err := split(ymd, 4, 2, 2)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	return join(p[1], p[2], p[0])
}

// ScreenToFileDate is the date half of MOVFIL: MMDDYYYY to YYYYMMDD.
func ScreenToFileDate(mdy cobolnum.Dec) (cobolnum.Dec, error) {
	p, err := split(mdy, 2, 2, 4)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	return join(p[2], p[0], p[1])
}

// DateInvalid is the DATCHK subroutine: it returns indicator 59 (the date in WMDY is
// bad). A zero date is allowed. February 29 is accepted when the year divides by 4
// (DIV 4, MVR), with no century rule, as the source has it.
func DateInvalid(wmdy cobolnum.Dec) (bool, error) {
	if wmdy.Num().Cmp(cobolnum.FromInt64(0)) == 0 {
		return false, nil
	}
	p, err := split(wmdy, 2, 2, 4)
	if err != nil {
		return false, err
	}
	wmm, wdd, wyyyy := p[0], p[1], p[2]
	if wmm.Num().Cmp(cobolnum.FromInt64(1)) < 0 || wmm.Num().Cmp(cobolnum.FromInt64(12)) > 0 {
		return true, nil
	}
	if wdd.Num().Cmp(cobolnum.FromInt64(1)) < 0 {
		return true, nil
	}
	if wmm.Num().Cmp(cobolnum.FromInt64(2)) == 0 && wdd.Num().Cmp(cobolnum.FromInt64(29)) == 0 {
		_, rem, err := rpgops.Div(picYYYY, wyyyy.Num(), cobolnum.FromInt64(4), false) // WYYYY DIV 4 WQ
		if err != nil {
			return false, domainerr.Wrap(domainerr.Internal, "leap year check failed", err)
		}
		wr, err := rpgops.Mvr(picMM, rem) // MVR WR
		if err != nil {
			return false, domainerr.Wrap(domainerr.Internal, "leap year check failed", err)
		}
		if wr.Num().Cmp(cobolnum.FromInt64(0)) == 0 {
			return false, nil
		}
	}
	m, err := strconv.Atoi(wmm.Plain())
	if err != nil {
		return false, domainerr.Wrap(domainerr.Internal, "month is not numeric", err)
	}
	return wdd.Num().Cmp(cobolnum.FromInt64(int64(days[m-1]))) > 0, nil
}

// NextEmployeeNumber is ADDEMP's EMEMP# ADD 1 D1EMP: the stored 5,0 result, with the
// high-order digit lost on 99999 as on the host.
func NextEmployeeNumber(highest cobolnum.Dec) (cobolnum.Dec, error) {
	r, err := rpgops.Add(PicEmp, highest.Num(), cobolnum.FromInt64(1), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	return r.Dec, nil
}

// NoteSequence is X MULT 10 ENSEQ for note line x (1..10): the 3,0 result.
func NoteSequence(x int) (cobolnum.Dec, error) {
	r, err := rpgops.Mult(PicSeq, cobolnum.FromInt64(int64(x)), cobolnum.FromInt64(10), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	return r.Dec, nil
}
