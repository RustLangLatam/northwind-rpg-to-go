// Package domain holds the types of the NW490R product selection window. It never
// imports generated protobuf code: the handler maps between wire messages and these.
package domain

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/rpgops"
)

// Sizes taken from the RPG source and the display file.
const (
	// SubfileSize is SFLSIZ(0300) and the `RRN ANDLT 300` test of LOAD.
	SubfileSize = 300
	// PageSize is SFLPAG(0010).
	PageSize = 10
	// PosLen is W1POS, 20A.
	PosLen = 20
	// NameLen is W1NAME, 36A.
	NameLen = 36
	// OptSelect is the W1OPT value that selects a row.
	OptSelect = "1"
)

// Error codes (prefix NW23): 1xx validation, 2xx domain, 500 internal.
const (
	CodePosTooLong      = "NW23101"
	CodePkeyRange       = "NW23102"
	CodeRowNotOnPage    = "NW23103"
	CodeOptionInvalid   = "NW23104"
	CodeKeyInvalid      = "NW23105"
	CodeListUnavailable = "NW23201"
	CodeInternal        = "NW23500"
)

// ErrKeyNotRepresentable marks a positioning value the database cannot hold.
var ErrKeyNotRepresentable = errors.New("nw490r: positioning value not representable")

// ProductRow is one record of PRDMSTL1 as the LOAD subroutine reads it: the product
// number (PMPRD#, 5,0) and the name (PMNAME, 40A).
type ProductRow struct {
	Number cobolnum.Dec
	Name   string
}

// ListRow is one W1SFL record: W1KEY (5,0) and W1NAME (36A). W1OPT is always blank
// as LOAD writes it.
type ListRow struct {
	Key  cobolnum.Dec
	Name string
}

// Option is one subfile row as READC returns it: W1OPT and the record's W1KEY.
type Option struct {
	Opt string
	Key string
}

// PkeyPic is the picture of PKEY and W1KEY: signed 5,0.
func PkeyPic() cobolnum.Pic {
	p, err := rpgops.NewPic(5, 0)
	if err != nil { // 5,0 is a valid picture; kept as a guard against a changed rpgops
		panic("nw490r: PKEY picture: " + err.Error())
	}
	return p
}

// ParsePkey checks the *ENTRY parameter PKEY (5,0: -99999..99999).
func ParsePkey(v int32) (cobolnum.Dec, error) {
	const limit = 99999
	if v > limit || v < -limit {
		return cobolnum.Dec{}, domainerr.New(domainerr.InvalidArgument,
			CodePkeyRange+": pkey must be between -99999 and 99999 (5 digits)")
	}
	d, _, err := PkeyPic().ParseDec(strconv.Itoa(int(v)), cobolnum.Truncation)
	if err != nil {
		return cobolnum.Dec{}, domainerr.Wrap(domainerr.InvalidArgument, CodePkeyRange+": pkey must be between -99999 and 99999 (5 digits)", err)
	}
	return d, nil
}

// CheckPos validates W1POS (20A): longer values are an error, never truncated.
func CheckPos(pos string) error {
	if utf8.RuneCountInString(pos) > PosLen {
		return domainerr.New(domainerr.InvalidArgument,
			CodePosTooLong+": starting name must be at most 20 characters")
	}
	return nil
}

// SamePos compares two W1POS values as RPG compares character fields: blank padded.
func SamePos(a, b string) bool {
	return strings.TrimRight(a, " ") == strings.TrimRight(b, " ")
}

// FitName is MOVEL PMNAME W1NAME: the left 36 characters of the 40, blank padding
// beyond the value is kept off the wire only by the caller (the record is returned
// with its padding).
func FitName(name string) string {
	r := []rune(name)
	if len(r) > NameLen {
		r = r[:NameLen]
	}
	for len(r) < NameLen {
		r = append(r, ' ')
	}
	return string(r)
}
