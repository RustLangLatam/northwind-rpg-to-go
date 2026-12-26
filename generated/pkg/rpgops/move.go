package rpgops

// MOVE and MOVEL: ILE RPG Reference, operation codes MOVE (Move) and MOVEL
// (Move Left). Factor 2 is the source, result the receiving field. Without the
// P (pad) extender the part of the result that factor 2 does not reach keeps its
// old contents; with P it is blank (character result) or zero (numeric result)
// filled. Decimal positions are ignored: a move treats a numeric as a plain digit
// string aligned at its rightmost (MOVE) or leftmost (MOVEL) digit. All functions
// return the new result and never touch their arguments.

// MoveCC is MOVE with character factor 2 and character result: rightmost
// characters, aligned right; when factor 2 is longer, its leftmost are lost.
//
// Name = source type then result type; parameters = result, then factor 2, in RPG order.
func MoveCC(result, f2 Char, pad bool) Char {
	return Char{b: place(result.b, f2.b, false, pad, ' ')}
}

// MovelCC is MOVEL character to character: aligned left; when factor 2 is
// longer, its rightmost characters are lost.
//
// Name = source type then result type; parameters = result, then factor 2, in RPG order.
func MovelCC(result, f2 Char, pad bool) Char {
	return Char{b: place(result.b, f2.b, true, pad, ' ')}
}

// MoveNC is MOVE numeric to character: the digits become characters, the
// rightmost digit overpunched ('}' , 'J'..'R') when the value is negative. With a
// result shorter than factor 2 the overpunched digit is still the rightmost one, so
// it is kept: measured on IBM i 2026-12-24, MOVE -12345 to a 2-byte field gives '4N'
// (case NS1; overpunch cases NC1-NC4).
//
// Name = source type then result type; parameters = result, then factor 2, in RPG order.
func MoveNC(result Char, f2 Numeric, pad bool) Char {
	return Char{b: place(result.b, numChars(f2), false, pad, ' ')}
}

// MovelNC is MOVEL numeric to character; the overpunch is lost with the
// rightmost digit when the result is shorter than factor 2 (measured on IBM i
// 2026-12-24, cases NS3, NS4).
//
// Name = source type then result type; parameters = result, then factor 2, in RPG order.
func MovelNC(result Char, f2 Numeric, pad bool) Char {
	return Char{b: place(result.b, numChars(f2), true, pad, ' ')}
}

// MoveCN is MOVE character to numeric: the digit portion of each character
// moves; the result's sign is the zone of factor 2's rightmost character
// (negative for zone D only). A longer factor 2 loses its leftmost characters. A
// moved character whose digit portion is not 0-9 is ErrDecimalData and the result
// is unchanged (see charDigits).
//
// Name = source type then result type; parameters = result, then factor 2, in RPG order.
func MoveCN(result Numeric, f2 Char, pad bool) (Numeric, error) {
	d, err := charDigits(reached(f2.b, result.Len(), false))
	if err != nil {
		return Numeric{}, err
	}
	return mkNumeric(place([]byte(result.digits), d, false, pad, '0'), result.scale, charNegative(f2)), nil
}

// MovelCN is MOVEL character to numeric; the sign follows movelSign, with factor
// 2's sign the zone of its rightmost character (zone D negative), read even when that
// character is cut. Characters cut off are not checked for valid digits (measured,
// case CX2); a moved one that is not a digit is ErrDecimalData.
//
// Name = source type then result type; parameters = result, then factor 2, in RPG order.
func MovelCN(result Numeric, f2 Char, pad bool) (Numeric, error) {
	d, err := charDigits(reached(f2.b, result.Len(), true))
	if err != nil {
		return Numeric{}, err
	}
	neg := movelSign(result.neg, f2.Len(), result.Len(), charNegative(f2), pad)
	return mkNumeric(place([]byte(result.digits), d, true, pad, '0'), result.scale, neg), nil
}

// MoveNN is MOVE numeric to numeric: digits aligned right ignoring decimal
// positions, the sign of factor 2 becomes the sign of the result. When factor 2
// has more digits its leftmost digits are lost.
//
// Name = source type then result type; parameters = result, then factor 2, in RPG order.
func MoveNN(result, f2 Numeric, pad bool) Numeric {
	d := place([]byte(result.digits), []byte(f2.digits), false, pad, '0')
	return mkNumeric(d, result.scale, f2.neg)
}

// MovelNN is MOVEL numeric to numeric: digits aligned left, rightmost lost when
// factor 2 is longer; the sign follows movelSign.
//
// Name = source type then result type; parameters = result, then factor 2, in RPG order.
func MovelNN(result, f2 Numeric, pad bool) Numeric {
	d := place([]byte(result.digits), []byte(f2.digits), true, pad, '0')
	return mkNumeric(d, result.scale, movelSign(result.neg, f2.Len(), result.Len(), f2.neg, pad))
}

// movelSign is the sign a MOVEL to a numeric result leaves. Measured on IBM i
// 2026-12-24, identical in RPG IV (CRTBNDRPG) and RPG/400 (CRTRPGPGM), cases CL1-CL8
// and NL1-NL8: a factor 2 as long as the result or longer gives its own sign, even
// when its rightmost digit is cut off; a shorter one never reaches the result's
// rightmost (sign) position, so the result keeps its old sign, or is positive with
// P, whose zero fill replaces that position.
func movelSign(resultNeg bool, f2Len, resLen int, f2Neg, pad bool) bool {
	switch {
	case f2Len >= resLen:
		return f2Neg
	case pad:
		return false
	}
	return resultNeg
}

// reached is the part of src a move copies into n positions: its rightmost n
// (MOVE) or leftmost n (MOVEL) bytes.
func reached(src []byte, n int, left bool) []byte {
	switch {
	case len(src) <= n:
		return src
	case left:
		return src[:n]
	}
	return src[len(src)-n:]
}

// charNegative is the sign of a character field moved to a numeric: the zone of
// its rightmost character (see zoneNegative).
func charNegative(c Char) bool {
	return c.Len() > 0 && zoneNegative(c.b[c.Len()-1])
}
