// Package domain holds the supplier master record, the program's message table and the
// pure rules of NW300R (EDTCHK, the next supplier number). It imports no protobuf code.
package domain

import (
	"strconv"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/pkg/rpgops"
)

// Field lengths of the screen and of the record (DDS A-specs).
const (
	LenName = 40
	LenCont = 30
	LenTitl = 30
	LenAddr = 60
	LenCity = 15
	LenRegn = 15
	LenPost = 10
	LenCnty = 15
	LenPhon = 24
	LenFax  = 24
	LenHome = 80
	LenStat = 1
	LenPos  = 20 // C1POS
	LenOpt  = 1  // S1OPT
	LenConf = 1  // D2CONF
	// LenMsgLin is MSGLIN (78A); LenMsg is the length of a MSG array entry (50A).
	LenMsgLin = 78
	LenMsg    = 50
	// SflPage and SflSize are SFLPAG and SFLSIZ of the SFLCTL format.
	SflPage = 13
	SflSize = 500
	// MaxSupplier is the largest value of SMSUP# (5 digits).
	MaxSupplier = 99999
)

// SupPic is the picture of SMSUP# (5P 0) and of WSUP (*LIKE DEFINE SMSUP#).
var SupPic = cobolnum.Pic{Digits: 5, Scale: 0, Signed: true}

// Supplier is one SUPMSTR record.
type Supplier struct {
	Sup                                                  cobolnum.Dec
	Name, Cont, Titl, Addr, City, Regn, Post, Cnty, Phon string
	Fax, Home, Stat                                      string
}

// ListEntry is one subfile row (SFLREC).
type ListEntry struct {
	Sup              cobolnum.Dec
	Name, City, Cnty string
}

// The compile-time table MSG (** CTDATA MSG, PERRCD(1)), one 50-byte entry per line.
var msgTable = [8]string{
	"Customer not found",
	"Supplier changed",
	"Supplier added",
	"Supplier deleted",
	"Customer has products - not deleted",
	"No suppliers found",
	"Record in use by another user",
	"Unexpected error - call I.S. dept x4357",
}

// MsgNotFound and the other names are the MSG(n) indexes the program uses (1-based).
const (
	MsgNotFound = 1
	MsgChanged  = 2
	MsgAdded    = 3
	MsgDeleted  = 4
	MsgNoRows   = 6
)

// MovelMsg is MOVEL MSG(n) MSGLIN: the 50-byte entry replaces the left 50 bytes of the
// 78-byte line and the rest keeps its content. The returned line has no trailing blanks.
func MovelMsg(msglin string, n int) (string, error) {
	cur, err := rpgops.NewChar(LenMsgLin, msglin)
	if err != nil {
		return "", err
	}
	m, err := rpgops.NewChar(LenMsg, msgTable[n-1])
	if err != nil {
		return "", err
	}
	return rpgops.MovelCC(cur, m, false).Trimmed(), nil
}

// IsBlank is the RPG test "field = *BLANKS".
func IsBlank(s string) bool { return strings.TrimRight(s, " ") == "" }

// SameKey compares two fixed-length character values the way RPG does: under blank padding.
func SameKey(a, b string) bool { return strings.TrimRight(a, " ") == strings.TrimRight(b, " ") }

const validChars = "0123456789()-. " // DVALID

// Edit is the set of indicators EDTCHK leaves.
type Edit struct {
	Ind50, Ind51, Ind53, Ind54, Ind57 bool
}

// EdtChk is subroutine EDTCHK: the company name and the country are required and the
// phone number may only hold digits, parentheses, hyphen, period and blank.
// The fax check was removed in 1997 by the source: indicator 57 is never set on.
func EdtChk(s Supplier) Edit {
	var e Edit
	if IsBlank(s.Name) {
		e.Ind50, e.Ind51 = true, true
	}
	if IsBlank(s.Cnty) {
		e.Ind50, e.Ind53 = true, true
	}
	for _, r := range s.Phon { // VALID CHECK SMPHON: indicator 54 when a character is outside VALID
		if !strings.ContainsRune(validChars, r) {
			e.Ind54 = true
			break
		}
	}
	if e.Ind54 {
		e.Ind50 = true
	}
	return e
}

// NextSupplier is the ADDREC number logic: WSUP = 1, or the last number + 1 stored in
// a field of the picture of SMSUP#, so 99999 + 1 loses its high-order digit and gives 0.
func NextSupplier(last cobolnum.Dec, found bool) (cobolnum.Dec, error) {
	one, err := SupFromInt(1)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	if !found {
		r, err := rpgops.ZAdd(SupPic, one.Num(), false)
		return r.Dec, err
	}
	r, err := rpgops.Add(SupPic, last.Num(), one.Num(), false)
	return r.Dec, err
}

// SupFromInt stores n into a field of the picture of SMSUP#.
func SupFromInt(n int64) (cobolnum.Dec, error) {
	d, _, err := SupPic.ParseDec(strconv.FormatInt(n, 10), cobolnum.Truncation)
	return d, err
}

// SupFromText parses a plain decimal string into a SMSUP# field.
func SupFromText(s string) (cobolnum.Dec, error) {
	d, _, err := SupPic.ParseDec(s, cobolnum.Truncation)
	return d, err
}

// SupInt is the integer of a SMSUP# value, for the wire.
func SupInt(d cobolnum.Dec) (int64, error) { return strconv.ParseInt(d.Plain(), 10, 64) }
