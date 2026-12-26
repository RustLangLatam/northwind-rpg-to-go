package rpgops

import (
	"errors"
	"fmt"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"
)

// Edit codes and edit words: ILE RPG Reference, Built-in Functions %EDITC and %EDITW,
// and the Editing Numeric Fields appendix. Every rule below was measured on IBM i
// 2026-12-25 (PUB400, IBM i 7.5, CRTBNDRPG, job DECFMT period) by the probe ZZRPGP,
// cases EC1-EC186 and EW1-EW36 (docs/evidence/pub400-rpgops-edit-2026-12-25). The host
// rows cover %EDITC and %EDITW only; an O-spec edit code or edit word and a DDS
// EDTCDE/EDTWRD follow the same table per the Reference, which is assumed, not measured.
// Not measured, so refused with ErrEdit: the asterisk fill and floating currency
// (a '*' or a '$' that is not the first character of an edit word, and the * or $ second
// parameter of %EDITC), anything right of an edit word's body but '&', CR and '-',
// edit code Y on a field other than 6,0 or 8,0 (or negative on 8,0), and a field over
// 31 digits (a cobolnum.Dec cannot hold it). A job DECFMT other than period cannot be
// detected here: the comma decimal of DECFMT J is never produced.

// ErrEdit is returned for an edit code or an edit word this package does not
// reproduce, because it was not measured on IBM i.
var ErrEdit = errors.New("rpgops: edit code or edit word not measured")

// editCodes lists the commas, zero balance and sign codes by row: none, CR, trailing
// minus, floating minus. Inside a row the codes are: commas and zero balance, commas,
// zero balance, neither.
const editCodes = "1234ABCDJKLMNOPQ"

// EditC is %EDITC(v : code) for the field v (its picture is the field's length and
// decimals). Codes 1-4, A-D, J-Q, X, Y and Z, as measured (EC1-EC186):
//   - 1, 2, A, B, J, K, N, O insert commas; 3, 4, C, D, L, M, P, Q do not.
//   - 1-4 drop the sign; A-D add CR (two blanks when not negative); J-M a trailing minus
//     (a blank); N-Q a minus floating left of the first printed character, in one
//     extra leftmost position.
//   - Leading zeros of the integer part and the commas among them are blanks; the
//     decimal point and the decimals always print (-0.05 gives ".05"), and a field with
//     no decimals keeps its last digit. A zero value prints that way for 1, 3, A, C, J,
//     L, N, P (7,2 code 1 gives "      .00") and as all blanks of the same width for the
//     others.
//   - X is the digits zero filled, no point, the last digit overpunched when negative
//     (-1234.56 gives "012345O"); Z suppresses leading zeros, no point and no sign;
//     Y is nn/nn/nn (6,0) or nn/nn/nnnn (8,0) with only the leftmost zero suppressed
//     and the sign ignored (0 gives " 0/00/00").
//
// Trailing blanks are part of the result (code A on a positive value ends in two).
func EditC(v cobolnum.Dec, code byte) (string, error) {
	n, err := FromDec(v)
	if err != nil {
		return "", err
	}
	switch code {
	case 'X':
		return string(numChars(n)), nil
	case 'Z':
		return suppressLeading(n.digits), nil
	case 'Y':
		return editY(n)
	}
	i := strings.IndexByte(editCodes, code)
	if i < 0 {
		return "", fmt.Errorf("%w: edit code %q", ErrEdit, code)
	}
	out := editBody(n, i%4 < 2)
	switch i / 4 {
	case 1:
		out = append(out, signText(n.neg, "CR")...)
	case 2:
		out = append(out, signText(n.neg, "-")...)
	case 3:
		out = append([]byte{' '}, out...)
		if n.neg {
			f := strings.IndexFunc(string(out), func(r rune) bool { return r != ' ' })
			out[f-1] = '-'
		}
	}
	if i%2 == 1 && isZero(n) {
		return strings.Repeat(" ", len(out)), nil
	}
	return string(out), nil
}

// editBody is the integer part with suppressed leading zeros (and commas), then the
// decimal point and decimals.
func editBody(n Numeric, commas bool) []byte {
	whole, frac := n.digits[:len(n.digits)-n.scale], n.digits[len(n.digits)-n.scale:]
	out := make([]byte, 0, len(n.digits)+len(n.digits)/3+1)
	sig := false
	for k := 0; k < len(whole); k++ {
		if commas && k > 0 && (len(whole)-k)%3 == 0 {
			out = append(out, pick(sig, ',', ' '))
		}
		keepLast := k == len(whole)-1 && n.scale == 0
		if !sig && whole[k] == '0' && !keepLast {
			out = append(out, ' ')
			continue
		}
		sig = true
		out = append(out, whole[k])
	}
	if n.scale > 0 {
		out = append(out, '.')
		out = append(out, frac...)
	}
	return out
}

func editY(n Numeric) (string, error) {
	d := n.digits
	if n.scale != 0 || (len(d) != 6 && len(d) != 8) || len(d) == 8 && n.neg {
		return "", fmt.Errorf("%w: edit code Y on %d,%d (measured on 6,0 and on 8,0 not negative)", ErrEdit, len(d), n.scale)
	}
	out := d[:2] + "/" + d[2:4] + "/" + d[4:]
	if out[0] == '0' {
		out = " " + out[1:]
	}
	return out, nil
}

// EditW is %EDITW(v : word) for the field v, as measured (EW1-EW36). The body of the
// word is its leftmost part holding one digit position (a blank, or the first '0') per
// digit of the field. Leading zeros print as blanks, and so does every constant left of
// the first significant digit, the decimal point included (-0.05 under "  ,   .  "
// gives "        5"); a '0' ends the suppression after its own position ("  ,000.00"
// for zero under " 0,   .  "). '&' is always a blank, and a '$' as the first character
// is a fixed currency symbol that always prints. Right of the body, '&' is a blank, a
// CR or '-' (after any '&') prints when the value is negative and is blanks otherwise,
// and nothing else was measured there, so any other character is refused.
func EditW(v cobolnum.Dec, word string) (string, error) {
	n, err := FromDec(v)
	if err != nil {
		return "", err
	}
	out := make([]byte, 0, len(word))
	k, sig, stop := 0, false, false
	i := 0
	for ; i < len(word) && k < len(n.digits); i++ {
		c := word[i]
		switch {
		case c == ' ' || c == '0' && !stop:
			d := n.digits[k]
			k++
			sig = sig || d != '0'
			out = append(out, pick(sig, d, ' '))
			if c == '0' {
				stop, sig = true, true
			}
		case c == '*' || (c == '$' && i > 0):
			return "", fmt.Errorf("%w: %q in edit word %q", ErrEdit, c, word)
		case c == '&':
			out = append(out, ' ')
		case c == '$':
			out = append(out, '$')
		default:
			out = append(out, pick(sig, c, ' '))
		}
	}
	if k < len(n.digits) {
		return "", fmt.Errorf("%w: edit word %q has %d digit positions for %d digits", ErrEdit, word, k, len(n.digits))
	}
	for i < len(word) && word[i] == '&' {
		out = append(out, ' ')
		i++
	}
	for _, st := range []string{"CR", "-"} {
		if strings.HasPrefix(word[i:], st) {
			out = append(out, signText(n.neg, st)...)
			i += len(st)
			break
		}
	}
	if i < len(word) {
		return "", fmt.Errorf("%w: %q after the body of edit word %q", ErrEdit, word[i:], word)
	}
	return string(out), nil
}

func pick(cond bool, a, b byte) byte {
	if cond {
		return a
	}
	return b
}

func signText(neg bool, s string) string {
	if neg {
		return s
	}
	return strings.Repeat(" ", len(s))
}

func isZero(n Numeric) bool { return strings.Trim(n.digits, "0") == "" }

// suppressLeading blanks the leading zeros of a digit string; all zeros is all blanks.
func suppressLeading(d string) string {
	t := strings.TrimLeft(d, "0")
	return strings.Repeat(" ", len(d)-len(t)) + t
}
