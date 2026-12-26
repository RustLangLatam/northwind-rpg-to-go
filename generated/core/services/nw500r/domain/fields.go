package domain

import (
	"strings"
	"unicode/utf8"

	"milton_prism/pkg/rpgops"
)

// Fit is MOVEL of s into a character field of n positions: cut on the right, or blank padded.
// A field holds single-byte characters; rpgops.NewChar does the move for ASCII, and a
// national character (one position each, as on the host) takes the same rule per character.
func Fit(n int, s string) string {
	if c, err := rpgops.NewChar(n, s); err == nil {
		return c.String()
	}
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	out := string(r)
	if pad := n - utf8.RuneCountInString(out); pad > 0 {
		out += strings.Repeat(" ", pad)
	}
	return out
}

// Fits reports whether s fits a field of n positions (a value longer than the field is refused, never cut).
func Fits(n int, s string) bool { return utf8.RuneCountInString(s) <= n }

// ValidatePtype checks the *ENTRY parameter PTYPE (3 characters).
func ValidatePtype(p string) error {
	if !Fits(TypeLen, p) {
		return InvalidArgument(CodeInvalidPtype, "Failure_Ptype_Too_Long: ptype must be at most 3 characters")
	}
	return nil
}
