// Package domain holds the NW190R field sizes, the key and the typed errors.
package domain

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"milton_prism/core/shared/domainerr"
)

// Sizes of the program's fields and of the subfile.
const (
	PageSize  = 10  // SFLPAG(0010) of W1CTL
	SflSize   = 300 // SFLSIZ(0300) and the RRN < 300 test of LOAD
	KeyLen    = 5   // W1KEY, CMCUST, PKEY
	NameLen   = 36  // W1NAME
	PosLen    = 20  // W1POS
	PosKeyLen = 40  // POSKEY, CMNAME
	OptLen    = 1   // W1OPT
)

// Format names of the display file.
const (
	FormatCtl  = "W1CTL"
	FormatSfl  = "W1SFL"
	NextReturn = "return"
)

// Key is the key that submitted a screen.
type Key int

const (
	KeyEnter Key = iota
	KeyCF12
)

// Customer is one CUSMSTL1 record as LOAD moves it into the subfile: W1KEY and W1NAME
// already cut to their field lengths.
type Customer struct {
	Key  string
	Name string
}

// SflRow is one subfile row of the display file.
type SflRow struct {
	Opt  string
	Key  string
	Name string
}

// Error codes of the service (prefix NW21).
const (
	CodeInvalidPos   = "NW21101"
	CodeInvalidPkey  = "NW21102"
	CodeInvalidRow   = "NW21103"
	CodeInvalidToken = "NW21104"
	CodeInvalidState = "NW21105"
	CodeUnavailable  = "NW21201"
	CodeInternal     = "NW21500"
)

// Invalid builds an InvalidArgument error whose message states the allowed range.
func Invalid(msg string) error { return domainerr.New(domainerr.InvalidArgument, msg) }

// CheckLen refuses a value longer than its field: a fixed-length field never takes a
// longer value silently cut.
func CheckLen(field, s string, n int) error {
	if utf8.RuneCountInString(s) > n {
		return Invalid(fmt.Sprintf("%s must be at most %d characters", field, n))
	}
	return nil
}

// Fit is MOVEL into a fixed-length character field of n characters: cut on the right, or
// blank padded on the right.
//
// PORT-GAP: [National characters cannot go through rpgops.Char] rpgops.Char holds ASCII
// only, so a customer name with a national letter of the job CCSID (an umlaut under 273)
// would be refused there; the move is done here, one character per position, which is
// the MOVEL result for single-byte data. A character that takes two bytes in the host
// CCSID is not measured.
func Fit(n int, s string) string {
	r := []rune(s)
	if len(r) >= n {
		return string(r[:n])
	}
	return s + strings.Repeat(" ", n-len(r))
}

// SameField is an equality test of two fixed-length character fields: equal under blank
// padding.
func SameField(a, b string) bool {
	return strings.TrimRight(a, " ") == strings.TrimRight(b, " ")
}
