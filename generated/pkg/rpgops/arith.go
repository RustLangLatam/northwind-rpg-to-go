package rpgops

import (
	"errors"
	"fmt"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"
)

// Arithmetic: ILE RPG Reference, operation codes Z-ADD, Z-SUB, ADD, SUB, MULT,
// DIV, MVR and the H (half adjust) extender. The result field is a cobolnum.Pic
// built with NewPic; the value is computed exactly, then stored by the RPG rule:
// decimals beyond the result's are dropped (toward zero), or rounded half away from
// zero with H, and high-order digits that do not fit are LOST: the stored value is
// silently truncated, and Result.Overflow reports that it happened (the size error
// an RPG (E) extender, ON-ERROR block or resulting indicator tests). Dropped
// decimals are not an overflow. Every operation returns a Result. Measured on IBM i
// 2026-12-24 with the default TRUNCNBR(*YES) (cases SO1-SO8): the fixed-form operations
// store the truncated value with no status at all (999 ADD 1 to 3,0 is 000 with the EQ
// indicator on), so Overflow is information the host program never sees. H rounds half
// away from zero for negatives too (-0.005 to 2 decimals is -0.01; HA1-HA7).
// Ceiling: cobolnum pictures stop at 31 digits, so arithmetic is limited to 31 digits
// (RPG allows 63). A field over 31 digits is move-only (Numeric.Dec returns
// ErrTooWide); arithmetic on it is unsupported.

// Result is the stored value of an arithmetic operation. Dec is the field after the
// store (it embeds, so Plain, Num, Pic work on the Result); Overflow is true when
// high-order digits were lost.
type Result struct {
	cobolnum.Dec
	Overflow bool
}

// ErrDivideByZero is RPG runtime error RNQ0102 (divide by zero).
var ErrDivideByZero = errors.New("rpgops: divide by zero")

// ErrPic is returned for a result picture the runtime cannot honour.
var ErrPic = errors.New("rpgops: invalid result picture")

// exact keeps every intermediate digit of an operation on two 31-digit operands.
var exact = cobolnum.Ctx{Digits: 126}

// NewPic is the picture of an RPG numeric result field: signed, digits 1..31,
// scale 0..digits.
func NewPic(digits, scale int) (cobolnum.Pic, error) {
	p := cobolnum.Pic{Digits: digits, Scale: scale, Signed: true}
	if err := p.Validate(); err != nil || scale < 0 || scale > digits {
		return cobolnum.Pic{}, fmt.Errorf("%w: digits %d scale %d", ErrPic, digits, scale)
	}
	return p, nil
}

func mode(half bool) cobolnum.Rounding {
	if half {
		return cobolnum.Rounded
	}
	return cobolnum.Truncation
}

func store(res cobolnum.Pic, n cobolnum.Num, half bool) (Result, error) {
	if res.Digits < 1 || res.Digits > cobolnum.MaxDigits || res.Scale < 0 || res.Scale > res.Digits {
		return Result{}, fmt.Errorf("%w: digits %d scale %d", ErrPic, res.Digits, res.Scale)
	}
	if n.DivideByZero() {
		return Result{}, ErrDivideByZero
	}
	if n.Invalid() {
		return Result{}, fmt.Errorf("%w: invalid operand", ErrPic)
	}
	res.Signed = true
	d, overflow := res.Store(n, mode(half)) // RPG truncates silently; the bit is reported
	if !d.Valid() {
		return Result{}, ErrPic
	}
	return Result{Dec: d, Overflow: overflow}, nil
}

// ZAdd is Z-ADD: result = factor 2.
func ZAdd(res cobolnum.Pic, f2 cobolnum.Num, half bool) (Result, error) {
	return store(res, f2, half)
}

// ZSub is Z-SUB: result = -factor 2.
func ZSub(res cobolnum.Pic, f2 cobolnum.Num, half bool) (Result, error) {
	return store(res, f2.Neg(), half)
}

// Add is ADD: result = a + b. With factor 1 omitted the caller passes the
// result field's old value as a.
func Add(res cobolnum.Pic, a, b cobolnum.Num, half bool) (Result, error) {
	return store(res, exact.Add(a, b), half)
}

// Sub is SUB: result = a - b.
func Sub(res cobolnum.Pic, a, b cobolnum.Num, half bool) (Result, error) {
	return store(res, exact.Sub(a, b), half)
}

// Mult is MULT: result = a * b. The product is exact before it is stored.
func Mult(res cobolnum.Pic, a, b cobolnum.Num, half bool) (Result, error) {
	return store(res, exact.Mul(a, b), half)
}

// Div is DIV: quotient = a / b, plus the remainder a later MVR moves. The
// remainder is the true one, a - Q*b with Q the exact quotient truncated to the
// result's decimals only (never to its digits, so |remainder| < |b|), and it carries
// the dividend's sign. Measured on IBM i 2026-12-24: 99999 DIV 2 to 3,0 stores 999 and
// MVR gives 1, 12345 DIV 10 stores 234 and MVR 5 (cases DO1-DO4); -13 DIV 4 is -3 with
// remainder -1 and 13 DIV -4 is -3 with remainder 1 (DV1-DV7). With half true the
// returned remainder is not a host value: MVR after DIV(H) is compile error RNF5019
// (severity 30), so a generated service never calls Mvr after a half-adjusted Div.
// A zero divisor is ErrDivideByZero: the host stops with status 00102 and leaves both
// the quotient and the MVR field unchanged (DZ1-DZ3).
func Div(res cobolnum.Pic, a, b cobolnum.Num, half bool) (q Result, rem cobolnum.Num, err error) {
	quot := exact.Div(a, b)
	if q, err = store(res, quot, half); err != nil {
		return Result{}, cobolnum.Num{}, err
	}
	return q, exact.Sub(a, exact.Mul(truncScale(quot, res.Scale), b)), nil
}

var (
	tenPow31 = mustNum("10000000000000000000000000000000")
	one      = mustNum("1")
	zero     = mustNum("0")
)

func mustNum(s string) cobolnum.Num {
	n, err := cobolnum.ParseNum(s)
	if err != nil {
		panic(err)
	}
	return n
}

// truncScale truncates n toward zero to scale decimals without any limit on its
// integer digits (a Pic stops at 31): the integer part of n*10^scale is rebuilt
// from 31-digit chunks.
func truncScale(n cobolnum.Num, scale int) cobolnum.Num {
	shift := mustNum("1" + strings.Repeat("0", scale))
	x := exact.Mul(n, shift)
	chunk := cobolnum.Pic{Digits: cobolnum.MaxDigits, Signed: true}
	sum, weight := zero, one
	for x.Cmp(one) >= 0 || x.Cmp(one.Neg()) <= 0 {
		lo, _ := chunk.Store(x, cobolnum.Truncation) // low 31 digits of the integer part
		sum = exact.Add(sum, exact.Mul(lo.Num(), weight))
		x = exact.Div(exact.Sub(x, lo.Num()), tenPow31)
		weight = exact.Mul(weight, tenPow31)
	}
	return exact.Div(sum, shift)
}

// Mvr is MVR: store the remainder of the preceding Div into the result field.
func Mvr(res cobolnum.Pic, rem cobolnum.Num) (Result, error) {
	return store(res, rem, false)
}
