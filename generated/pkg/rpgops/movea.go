package rpgops

import "fmt"

// MOVEA: ILE RPG Reference, operation code MOVEA (Move Array). Arrays are
// slices of equal-length Char elements; start is the 1-based index (ARR,n). A
// character field is treated as an array of one-byte elements, so a MOVEA
// between an array and a field moves the concatenated bytes left-aligned from
// the starting element, and whatever is not reached keeps its old contents
// (blank/zero filled with the P extender). Numeric arrays are not covered. A start
// index of 0 or past the last element is ErrArray: measured on IBM i 2026-12-24, the
// host stops with status 00121 (array index error) and changes nothing (cases MA4,
// MA5, MA9); bytes past the array's end are dropped (MA6), P blanks the rest (MA7).

func flatten(arr []Char, start int) ([]byte, int, error) {
	if len(arr) == 0 || start < 1 || start > len(arr) {
		return nil, 0, fmt.Errorf("%w: start %d of %d elements", ErrArray, start, len(arr))
	}
	w := arr[0].Len()
	if w == 0 {
		return nil, 0, fmt.Errorf("%w: zero-width elements", ErrArray)
	}
	for i, e := range arr {
		if e.Len() != w {
			return nil, 0, fmt.Errorf("%w: element %d has length %d, element 1 has %d", ErrArray, i+1, e.Len(), w)
		}
	}
	var flat []byte
	for _, e := range arr[start-1:] {
		flat = append(flat, e.b...)
	}
	return flat, w, nil
}

// MoveAArrayToChar is MOVEA array,start to a character field: the elements from
// start on, concatenated, fill the field from its left.
func MoveAArrayToChar(result Char, arr []Char, start int, pad bool) (Char, error) {
	flat, _, err := flatten(arr, start)
	if err != nil {
		return Char{}, err
	}
	return Char{b: place(result.b, flat, true, pad, ' ')}, nil
}

// MoveACharToArray is MOVEA field to array,start: the field's bytes are cut into
// elements from start on; elements it does not reach are unchanged (blank with
// pad); bytes beyond the array's end are ignored.
func MoveACharToArray(arr []Char, start int, f2 Char, pad bool) ([]Char, error) {
	flat, w, err := flatten(arr, start)
	if err != nil {
		return nil, err
	}
	flat = place(flat, f2.b, true, pad, ' ')
	out := append([]Char(nil), arr...)
	for i := start - 1; i < len(arr); i++ {
		off := (i - start + 1) * w
		out[i] = Char{b: append([]byte(nil), flat[off:off+w]...)}
	}
	return out, nil
}

// MoveAIndicators is MOVEA from a character field to *IN,nn: each character becomes
// one indicator from nn on (nn is 1-based into in, which holds *IN(1) at index 0, one
// byte per indicator, '1' on and '0' off). The host does not validate the characters:
// measured on IBM i 2026-12-24 (RPG IV and RPG/400, cases MA1, MA2, OMA1, IN1-IN3),
// MOVEA '1X0' stores 'X' in *IN62, which then tests neither on (IF *IN62 is false) nor
// off (IF *IN62 = *OFF is false). So the byte is stored as is; test an indicator with
// == '1' or == '0', never != '0'. Indicators past the field's length keep their value;
// characters past the end of in are ignored.
func MoveAIndicators(in []byte, nn int, f2 Char) ([]byte, error) {
	if nn < 1 || nn > len(in) {
		return nil, fmt.Errorf("%w: *IN(%d) of %d", ErrArray, nn, len(in))
	}
	out := append([]byte(nil), in...)
	copy(out[nn-1:], f2.b)
	return out, nil
}

// IndicatorsToChar is MOVEA *IN,nn to a character field of length n: the indicator
// bytes as they are, the reverse of MoveAIndicators. A byte that is not a single-byte
// character (>= 0x80) is ErrText.
func IndicatorsToChar(in []byte, nn, n int) (Char, error) {
	if nn < 1 || n < 1 || nn-1+n > len(in) {
		return Char{}, fmt.Errorf("%w: *IN(%d) length %d of %d", ErrArray, nn, n, len(in))
	}
	return NewChar(n, string(in[nn-1:nn-1+n]))
}
