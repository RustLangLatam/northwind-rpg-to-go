// Package rpgops holds the runtime helpers a generated Go service calls to
// reproduce ILE RPG data-movement and arithmetic semantics exactly: MOVE, MOVEL,
// MOVEA, Z-ADD, Z-SUB, ADD, SUB, MULT, DIV, MVR, fixed-length character fields and
// the half-adjust (H) extender. There are no floats anywhere: decimals are
// cobolnum-go values (arithmetic, up to 31 digits) or Numeric digit strings (moves,
// up to 63 digits). Standard library plus cobolnum-go only, pure functions, no cgo.
//
// The rules come from the IBM ILE RPG Reference (Operation Codes: MOVE, MOVEL,
// MOVEA, Z-ADD, Z-SUB, ADD, SUB, MULT, DIV, MVR; Operation Extenders: H and P). The
// points the Reference left open were measured on IBM i 2026-12-24 (PUB400, IBM i
// 7.5, RPG IV through CRTBNDRPG and the MOVEL, zone and MOVEA cases also through
// RPG/400 CRTRPGPGM, which agreed on every one); the doc comments and the golden tests
// cite the probe's case ids, and the evidence is in
// docs/evidence/pub400-rpgops-semantics-2026-12-24.
//
// Naming rule for the Move* functions: the name is the source type then the result
// type (MoveCN = character source, numeric result); the parameters are the result
// field first, then factor 2, in RPG order (result, factor 2, pad).
//
// Arithmetic operations return a Result carrying the stored value and an Overflow
// bit (size error); a field over 31 digits is move-only (see Numeric.Dec).
//
// Not measured, so still unsure: fields of 32-63 digits (moves only here), packed,
// binary and float operands of a move (Numeric is a digit string), and the code page:
// a Char holds the CCSID 37 stand-in of each EBCDIC byte (see cp037), so a host job
// in another CCSID must convert at the boundary. The remainder Div returns for a
// half-adjusted DIV has no host value at all (MVR after DIV(H) does not compile).
package rpgops

import (
	"errors"
	"fmt"
)

// MaxDigits is the longest RPG numeric field (packed or zoned), in digits.
const MaxDigits = 63

var (
	// ErrLength is returned for a field length or digit count outside its range.
	ErrLength = errors.New("rpgops: invalid field length")
	// ErrText is returned for text that is not a plain decimal number.
	ErrText = errors.New("rpgops: invalid numeric text")
	// ErrTooWide is returned by Numeric.Dec for a field over 31 digits (move-only).
	ErrTooWide = errors.New("rpgops: numeric field wider than 31 digits")
	// ErrArray is returned for an array argument that is empty, ragged or indexed out of range.
	ErrArray = errors.New("rpgops: invalid array")
	// ErrDecimalData is the host's decimal data error (status 00907, RNQ0907 / RPG0907):
	// a character moved to a numeric whose digit portion is not 0-9.
	ErrDecimalData = errors.New("rpgops: decimal data error")
)

// Char is a fixed-length RPG character field (A-spec / D-spec "A" length n):
// it always holds exactly Len bytes, blank padded on the right. It is immutable;
// every operation returns a new value. The zero Char has length 0 and is not a
// usable field. Fields hold single-byte characters, the stand-in for one EBCDIC
// character each: the conversion from UTF-8 or a code page happens at the boundary
// (the generated service's I/O layer), never inside this package. NewChar enforces it.
type Char struct{ b []byte }

// NewChar builds a character field of the given length from s, as EVAL/MOVEL
// into a field does: a longer s is cut on the right, a shorter one is blank
// padded on the right. Any byte >= 0x80 is ErrText: only ASCII is a single-byte
// character here (see Char).
func NewChar(length int, s string) (Char, error) {
	if length < 1 {
		return Char{}, fmt.Errorf("%w: %d", ErrLength, length)
	}
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return Char{}, fmt.Errorf("%w: byte 0x%02x at %d is not a single-byte character", ErrText, s[i], i)
		}
	}
	b := make([]byte, length)
	n := copy(b, s)
	for i := n; i < length; i++ {
		b[i] = ' '
	}
	return Char{b: b}, nil
}

// Len is the declared length.
func (c Char) Len() int { return len(c.b) }

// String is the whole field, padding included.
func (c Char) String() string { return string(c.b) }

// Bytes returns a copy of the field.
func (c Char) Bytes() []byte { return append([]byte(nil), c.b...) }

// Trimmed is the field without its trailing blanks (RPG %TRIMR).
func (c Char) Trimmed() string {
	n := len(c.b)
	for n > 0 && c.b[n-1] == ' ' {
		n--
	}
	return string(c.b[:n])
}

// Equal reports whether both fields hold the same bytes (RPG compares
// character fields of different length by padding the shorter with blanks).
func (c Char) Equal(o Char) bool {
	n := max(len(c.b), len(o.b))
	for i := 0; i < n; i++ {
		if at(c.b, i) != at(o.b, i) {
			return false
		}
	}
	return true
}

func at(b []byte, i int) byte {
	if i < len(b) {
		return b[i]
	}
	return ' '
}

// place copies src into a copy of dst, aligned right or left. A longer src is
// cut on the side that does not fit (MOVE: leftmost lost; MOVEL: rightmost lost).
// A shorter src leaves the rest of dst unchanged, or filled with fill when pad.
func place(dst, src []byte, left, pad bool, fill byte) []byte {
	out := append([]byte(nil), dst...)
	switch {
	case len(src) >= len(out) && left:
		copy(out, src)
	case len(src) >= len(out):
		copy(out, src[len(src)-len(out):])
	case left:
		if pad {
			for i := len(src); i < len(out); i++ {
				out[i] = fill
			}
		}
		copy(out, src)
	default:
		if pad {
			for i := 0; i < len(out)-len(src); i++ {
				out[i] = fill
			}
		}
		copy(out[len(out)-len(src):], src)
	}
	return out
}
