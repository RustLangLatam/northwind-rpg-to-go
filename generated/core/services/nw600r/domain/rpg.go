package domain

import (
	"fmt"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/pkg/rpgops"
)

// Dec is an RPG numeric field value.
type Dec = cobolnum.Dec

// Pictures of the program's numeric fields (declaration or DDS length and decimals).
var (
	PicOrd    = pic(7, 0)  // H1ORD, NXTORD, WORD, ODORD#
	PicEmp    = pic(5, 0)  // H1EMP, WEMP
	PicDate   = pic(6, 0)  // H1ODAT, H1RDAT, WMDY6, UDATE
	PicFrt    = pic(7, 2)  // H1FRT, L0FRT
	PicPrd    = pic(5, 0)  // LPRDnn, WPRD
	PicQty    = pic(5, 0)  // LQTYnn
	PicPrc    = pic(7, 2)  // LPRCnn
	PicDsc    = pic(2, 0)  // LDSCnn
	PicExt    = pic(9, 2)  // LEXTnn
	PicTot    = pic(11, 2) // WTOT, WGRS, L0TOT, OHTOTL
	PicDamt   = pic(13, 2) // WDAMT
	PicLine   = pic(3, 0)  // ODLIN#, WLIN, I, J
	PicCymd   = pic(7, 0)  // WCYMD, WTMP, OHODAT
	PicDisc   = pic(3, 2)  // ODDISC
	PicPct    = pic(5, 4)  // WPCT of NW620R
	PicNet    = pic(9, 2)  // WNET of NW620R
	PicPrice  = pic(9, 2)  // PMPRIC, ODPRIC
	PicMM     = pic(2, 0)  // WMM, WDD, WYY
	PicMMDD   = pic(4, 0)  // WMMDD
	PicCyy    = pic(3, 0)  // WCYY
	PicStock  = pic(5, 0)  // PMSTCK
	PicEntD   = pic(6, 0)  // OHENTD
	PicInvTot = pic(11, 2) // WSUB, WTOT, WEXT of NW620R, OHFRT widened
)

func pic(digits, scale int) cobolnum.Pic {
	return cobolnum.Pic{Digits: digits, Scale: scale, Signed: true}
}

// Calc evaluates RPG operations through rpgops. The first error sticks: later operations
// do nothing and return a zero value, so a sequence reads like the calculation specs and
// the caller checks Err once. Overflow (lost high-order digits) is not an error: the host
// stores the truncated value without any status.
type Calc struct{ Err error }

func (c *Calc) fail(err error) { c.Err = err }

// Dec parses plain decimal text into the picture (a value this service wrote itself).
func (c *Calc) Dec(p cobolnum.Pic, text string) Dec {
	if c.Err != nil {
		return p.Zero()
	}
	d, _, err := p.ParseDec(strings.TrimSpace(text), cobolnum.Truncation)
	if err != nil {
		c.fail(fmt.Errorf("numeric field of %d,%d: %w", p.Digits, p.Scale, err))
		return p.Zero()
	}
	return d
}

// Lit is a numeric literal of the calculation specs (100, 10000, 1).
func (c *Calc) Lit(text string) Dec {
	digits, scale := 0, 0
	if i := strings.IndexByte(text, '.'); i >= 0 {
		scale = len(text) - i - 1
		digits = len(text) - 1
	} else {
		digits = len(text)
	}
	return c.Dec(pic(digits, scale), text)
}

// ZAdd is Z-ADD (H when half).
func (c *Calc) ZAdd(p cobolnum.Pic, f2 Dec, half bool) Dec {
	if c.Err != nil {
		return p.Zero()
	}
	r, err := rpgops.ZAdd(p, f2.Num(), half)
	if err != nil {
		c.fail(err)
		return p.Zero()
	}
	return r.Dec
}

// Add is ADD: result = a + b.
func (c *Calc) Add(p cobolnum.Pic, a, b Dec, half bool) Dec {
	if c.Err != nil {
		return p.Zero()
	}
	r, err := rpgops.Add(p, a.Num(), b.Num(), half)
	if err != nil {
		c.fail(err)
		return p.Zero()
	}
	return r.Dec
}

// Sub is SUB: result = a - b.
func (c *Calc) Sub(p cobolnum.Pic, a, b Dec, half bool) Dec {
	if c.Err != nil {
		return p.Zero()
	}
	r, err := rpgops.Sub(p, a.Num(), b.Num(), half)
	if err != nil {
		c.fail(err)
		return p.Zero()
	}
	return r.Dec
}

// Mult is MULT: result = a * b.
func (c *Calc) Mult(p cobolnum.Pic, a, b Dec, half bool) Dec {
	if c.Err != nil {
		return p.Zero()
	}
	r, err := rpgops.Mult(p, a.Num(), b.Num(), half)
	if err != nil {
		c.fail(err)
		return p.Zero()
	}
	return r.Dec
}

// Div is DIV; the remainder is what a following MVR (Mvr) stores.
func (c *Calc) Div(p cobolnum.Pic, a, b Dec, half bool) (Dec, cobolnum.Num) {
	if c.Err != nil {
		return p.Zero(), cobolnum.Num{}
	}
	q, rem, err := rpgops.Div(p, a.Num(), b.Num(), half)
	if err != nil {
		c.fail(err)
		return p.Zero(), cobolnum.Num{}
	}
	return q.Dec, rem
}

// Mvr is MVR: the remainder of the preceding Div into the result field.
func (c *Calc) Mvr(p cobolnum.Pic, rem cobolnum.Num) Dec {
	if c.Err != nil {
		return p.Zero()
	}
	r, err := rpgops.Mvr(p, rem)
	if err != nil {
		c.fail(err)
		return p.Zero()
	}
	return r.Dec
}

// Zero reports whether d equals zero (IFEQ 0).
func Zero(d Dec) bool { return d.Cmp(pic(1, 0).Zero()) == 0 }

// Char fits s to a character field of length n (MOVEL into a blank field).
//
// PORT-GAP: [Character fields hold single-byte ASCII only] rpgops.Char is the stand-in for
// one EBCDIC character per byte and refuses any byte of 0x80 or more, so a name, address or
// ship-to text with an accented letter or any other non-ASCII character is refused
// (InvalidArgument) instead of being stored in the file's CCSID. Such text cannot be entered
// or read through this service.
func Char(n int, s string) (rpgops.Char, error) {
	ch, err := rpgops.NewChar(n, s)
	if err != nil {
		return rpgops.Char{}, TextNotSingleByte(fmt.Sprintf("a field of %d characters holds single-byte characters only", n))
	}
	return ch, nil
}

// Fit is MOVEL of s into a character field of length n, returned without its blank padding.
func Fit(n int, s string) (string, error) {
	ch, err := Char(n, s)
	if err != nil {
		return "", err
	}
	return ch.Trimmed(), nil
}

// IsBlank is the comparison with *BLANKS.
func IsBlank(s string) bool { return strings.Trim(s, " ") == "" }

// Cat is the CAT operation with one blank between the operands: the trailing blanks of
// factor 1 are dropped, the blank is inserted, and the result is cut to n characters.
func Cat(n int, f1, f2 string) (string, error) {
	return Fit(n, strings.TrimRight(f1, " ")+" "+f2)
}

// daysInMonth is the compile-time array DAYS (PERRCD 12), byte for byte.
const daysInMonth = "312831303130313130313031"

// DateCheck is the DATCHK copy member on a MMDDYY date (6,0): it reports whether indicator
// 59 would be on. A zero date is accepted: the orders program tests zero itself where a
// date is required, and leaves a zero required date empty.
//
// PORT-GAP: [DATCHK source is not available, so its rules are inferred] The copy member
// qrpglesrc/datchk.rpgle is not in the workspace; only its two indicator sites (59 off at
// line 13, on at line 27) are known. The port accepts zero, requires a month of 1 to 12 and
// a day of 1 to the month's length from the DAYS table, with 29 days in February when the
// two-digit year divides by 4 (right for the 1940 to 2039 window). Any other rule of the
// original is lost.
func (c *Calc) DateCheck(mdy Dec) (invalid bool) {
	if Zero(mdy) {
		return false
	}
	mm, rem := c.Div(PicMM, mdy, c.Lit("10000"), false)
	mmdd := c.Mvr(PicMMDD, rem)
	dd, rem2 := c.Div(PicMM, mmdd, c.Lit("100"), false)
	yy := c.Mvr(PicMM, rem2)
	if c.Err != nil {
		return true
	}
	if mm.Cmp(c.Lit("1")) < 0 || mm.Cmp(c.Lit("12")) > 0 {
		return true
	}
	idx := parseSmall(mm.Plain())
	days := c.Dec(PicMM, daysInMonth[(idx-1)*2:idx*2])
	if idx == 2 {
		_, r := c.Div(PicMM, yy, c.Lit("4"), false)
		if Zero(c.Mvr(PicMM, r)) {
			days = c.Lit("29")
		}
	}
	return dd.Cmp(c.Lit("1")) < 0 || dd.Cmp(days) > 0
}

// parseSmall reads a plain one or two digit number (a month index).
func parseSmall(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = n*10 + int(s[i]-'0')
	}
	return n
}

// CvtCym is the CVTCYM subroutine: MMDDYY to CYYMMDD with the window YY < 40 is 20YY.
func (c *Calc) CvtCym(mdy Dec) Dec {
	mm, rem := c.Div(PicMM, mdy, c.Lit("10000"), false)
	mmdd := c.Mvr(PicMMDD, rem)
	dd, rem2 := c.Div(PicMM, mmdd, c.Lit("100"), false)
	yy := c.Mvr(PicMM, rem2)
	var cymd Dec
	if yy.Cmp(c.Lit("40")) < 0 {
		cymd = c.ZAdd(PicCymd, c.Lit("1000000"), false)
	} else {
		cymd = c.ZAdd(PicCymd, c.Lit("0"), false)
	}
	tmp := c.Mult(PicCymd, yy, c.Lit("10000"), false)
	cymd = c.Add(PicCymd, cymd, tmp, false)
	tmp = c.Mult(PicCymd, mm, c.Lit("100"), false)
	cymd = c.Add(PicCymd, cymd, tmp, false)
	return c.Add(PicCymd, cymd, dd, false)
}

// Extend is the arithmetic of CALC for one line: EXTENDED = PRICE * QTY - DISCOUNT, the
// gross and the discount amount both rounded half away from zero (MULT(H), DIV(H)).
func (c *Calc) Extend(prc, qty, dsc Dec) Dec {
	wgrs := c.Mult(PicTot, prc, qty, true)
	wdamt := c.Mult(PicDamt, wgrs, dsc, false)
	wdamt, _ = c.Div(PicDamt, wdamt, c.Lit("100"), true)
	return c.Sub(PicExt, wgrs, wdamt, false)
}
