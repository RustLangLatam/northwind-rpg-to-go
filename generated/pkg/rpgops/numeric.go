package rpgops

import (
	"fmt"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"
)

// Numeric is an RPG numeric field as the MOVE family sees it: Len decimal
// digits (1..63), the last Scale of them after the decimal point, and a sign.
// It is a digit string, never a float. Convert to a cobolnum.Dec with Dec (up to
// 31 digits) for arithmetic. A negative zero is normalised to zero, as the host
// does: measured on IBM i 2026-12-24, MOVE of '00}' (x'F0F0D0') to a zoned field
// stores x'F0F0F0', and Z-SUB 0, 5 ADD -5 and -1 MULT 0 store a positive zero
// (zoned x'F0F0F0', packed x'000F') with the EQ indicator on (cases NZ1-NZ10).
type Numeric struct {
	digits string // exactly Len bytes '0'..'9'
	scale  int
	neg    bool
}

// NewNumeric builds a field of the given digits and scale from plain decimal
// text ("-12.5"), by the store rule: surplus low-order decimals are dropped, and
// surplus high-order digits are lost without error.
func NewNumeric(digits, scale int, text string) (Numeric, error) {
	if digits < 1 || digits > MaxDigits || scale < 0 || scale > digits {
		return Numeric{}, fmt.Errorf("%w: digits %d scale %d", ErrLength, digits, scale)
	}
	orig, neg := text, false
	switch {
	case strings.HasPrefix(text, "-"):
		neg, text = true, text[1:]
	case strings.HasPrefix(text, "+"):
		text = text[1:]
	}
	ip, fp, _ := strings.Cut(text, ".")
	if ip == "" && fp == "" || !allDigits(ip) || !allDigits(fp) {
		return Numeric{}, fmt.Errorf("%w: %q", ErrText, orig)
	}
	fp = (fp + strings.Repeat("0", scale))[:scale]
	whole := digits - scale
	ip = strings.Repeat("0", whole) + ip
	ip = ip[len(ip)-whole:]
	return mkNumeric([]byte(ip+fp), scale, neg), nil
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func mkNumeric(d []byte, scale int, neg bool) Numeric {
	if strings.Trim(string(d), "0") == "" {
		neg = false
	}
	return Numeric{digits: string(d), scale: scale, neg: neg}
}

// FromDec converts a cobolnum value (any scale 0..Digits) to a Numeric of the same shape.
func FromDec(d cobolnum.Dec) (Numeric, error) {
	p := d.Pic()
	if !d.Valid() || p.Scale < 0 || p.Scale > p.Digits {
		return Numeric{}, fmt.Errorf("%w: invalid picture", ErrLength)
	}
	return NewNumeric(p.Digits, p.Scale, d.Plain())
}

// Len is the digit count.
func (n Numeric) Len() int { return len(n.digits) }

// Scale is the decimal-position count.
func (n Numeric) Scale() int { return n.scale }

// Negative reports a negative value.
func (n Numeric) Negative() bool { return n.neg }

// String is the plain decimal text with exactly Scale decimals, e.g. "-0012.50".
func (n Numeric) String() string {
	s := n.digits
	if n.scale > 0 {
		whole := s[:len(s)-n.scale]
		if whole == "" {
			whole = "0"
		}
		s = whole + "." + s[len(s)-n.scale:]
	}
	if n.neg {
		s = "-" + s
	}
	return s
}

// Dec converts to a cobolnum value. A field over 31 digits is move-only: it does not
// fit cobolnum, Dec returns ErrTooWide, and arithmetic on it is unsupported.
func (n Numeric) Dec() (cobolnum.Dec, error) {
	if len(n.digits) > cobolnum.MaxDigits {
		return cobolnum.Dec{}, fmt.Errorf("%w: %d digits", ErrTooWide, len(n.digits))
	}
	p := cobolnum.Pic{Digits: len(n.digits), Scale: n.scale, Signed: true}
	d, _, err := p.ParseDec(n.String(), cobolnum.Truncation)
	return d, err
}

// zoned overpunch of the rightmost digit, ASCII rendering of EBCDIC zone D:
// '}' is -0 and 'J'..'R' are -1..-9; the positive zone F is the plain digit.
func overpunchNeg(d byte) byte {
	if d == '0' {
		return '}'
	}
	return 'J' + (d - '1')
}

// cp037 is the EBCDIC (CCSID 37) code point of each single-byte character a Char
// holds: the boundary converts host text to these ASCII stand-ins, so '}' is x'D0',
// 'J' x'D1', '{' x'C0', a blank x'40' and '.' x'4B'.
var cp037 = [128]byte{
	0x00, 0x01, 0x02, 0x03, 0x37, 0x2D, 0x2E, 0x2F, 0x16, 0x05, 0x25, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F,
	0x10, 0x11, 0x12, 0x13, 0x3C, 0x3D, 0x32, 0x26, 0x18, 0x19, 0x3F, 0x27, 0x1C, 0x1D, 0x1E, 0x1F,
	0x40, 0x5A, 0x7F, 0x7B, 0x5B, 0x6C, 0x50, 0x7D, 0x4D, 0x5D, 0x5C, 0x4E, 0x6B, 0x60, 0x4B, 0x61,
	0xF0, 0xF1, 0xF2, 0xF3, 0xF4, 0xF5, 0xF6, 0xF7, 0xF8, 0xF9, 0x7A, 0x5E, 0x4C, 0x7E, 0x6E, 0x6F,
	0x7C, 0xC1, 0xC2, 0xC3, 0xC4, 0xC5, 0xC6, 0xC7, 0xC8, 0xC9, 0xD1, 0xD2, 0xD3, 0xD4, 0xD5, 0xD6,
	0xD7, 0xD8, 0xD9, 0xE2, 0xE3, 0xE4, 0xE5, 0xE6, 0xE7, 0xE8, 0xE9, 0xBA, 0xE0, 0xBB, 0xB0, 0x6D,
	0x79, 0x81, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89, 0x91, 0x92, 0x93, 0x94, 0x95, 0x96,
	0x97, 0x98, 0x99, 0xA2, 0xA3, 0xA4, 0xA5, 0xA6, 0xA7, 0xA8, 0xA9, 0xC0, 0x4F, 0xD0, 0xA1, 0x07,
}

// charDigits is the digit portion of each character moved to a numeric: the low four
// bits of its EBCDIC code point. Measured on IBM i 2026-12-24 (cases CD1-CD10, CX1-CX3):
// 'A' x'C1' gives 1, 'S' x'E2' 2, 'z' x'A9' 9, 'j' x'91' 1, '{' x'C0' and a blank x'40'
// give 0; a low nibble above 9 ('.' x'4B', '$' x'5B', '+' x'4E') is a decimal data
// error (status 00907) that leaves the result unchanged. Only the characters the move
// reaches are checked. Bytes outside a Char's range never get here (NewChar).
func charDigits(src []byte) ([]byte, error) {
	out := make([]byte, len(src))
	for i, b := range src {
		nib := cp037[b&0x7F] & 0x0F
		if nib > 9 {
			return nil, fmt.Errorf("%w: %q (x'%02X') at %d", ErrDecimalData, b, cp037[b&0x7F], i+1)
		}
		out[i] = '0' + nib
	}
	return out, nil
}

// zoneNegative reports a character whose EBCDIC zone is D ('}', 'J'..'R'), the only
// zone the host reads as a minus sign on a character-to-numeric move. Measured on IBM i
// 2026-12-24: zone B ('^' x'B0'), zone 6 ('-' x'60'), zone 9 ('j' x'91'), zone 4 (blank)
// and zones C, E, F are all positive (cases CD4, CD6, CD7, CD10, CB1).
func zoneNegative(b byte) bool { return cp037[b&0x7F]>>4 == 0xD }

// numChars is a numeric as characters: its digits, the decimal point ignored,
// the rightmost digit overpunched when negative.
func numChars(n Numeric) []byte {
	b := []byte(n.digits)
	if n.neg {
		b[len(b)-1] = overpunchNeg(b[len(b)-1])
	}
	return b
}
