// Package domain holds the NW400R product master rules: the record, the messages of
// the program's MSG compile-time array and the edit rules of subroutine EDTPRD. It
// imports no transport and no generated protobuf code.
package domain

import (
	"strconv"

	"github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/rpgops"
)

// Field lengths and ranges taken from the DDS (PRDMST, NW400D) and the RPG declarations.
const (
	PageSize    = 12 // SFLPAG/SFLSIZ of SFLCTL
	NameLen     = 40 // D1NAME / PMNAME
	QpuLen      = 20 // D1QPU / PMQPU
	PosLen      = 20 // C1POS
	ListNameLen = 32 // S1NAME
	MaxPrd5     = 99999
	MaxCat3     = 999
)

// The MSG compile-time array (** CTDATA MSG), byte for byte, each 50 positions in the source.
const (
	MsgNotFound     = "Product not found"                  // MSG(1)
	MsgChanged      = "Product changed"                    // MSG(2)
	MsgAdded        = "Product added"                      // MSG(3)
	MsgDeleted      = "Product deleted"                    // MSG(4)
	MsgOnOrders     = "Product is on orders - not deleted" // MSG(5), never used by the program
	MsgNoProducts   = "No products found"                  // MSG(6)
	MsgNoMore       = "No more records"                    // MSG(7)
	MsgNameRequired = "Product name is required"           // MSG(8)
	MsgNoSupplier   = "Supplier not found"                 // MSG(9)
	MsgNoCategory   = "Category not found"                 // MSG(10)
	MsgNegStock     = "Stock cannot be negative"           // literal in EDTPRD
	MsgNegOnOrder   = "On order cannot be negative"        // literal in EDTPRD
	CategoryType    = "CAT"                                // WTYPE of GETNAM
	ModeChange      = "CHANGE"
	ModeAdd         = "ADD"
	ModeDisplay     = "DISPLAY"
)

// Product is one PRDMST record (the PRDMSTR format).
type Product struct {
	Prd  int64 // PMPRD#  5,0
	Name string
	Sup  int64 // PMSUP#  5,0
	Catg int64 // PMCATG  3,0
	Qpu  string
	Pric cobolnum.Dec // PMPRIC 9,2
	Stck int64        // PMSTCK 5,0
	Onor int64        // PMONOR 5,0
	Rolv int64        // PMROLV 5,0
	Disc string
}

// ListRow is one record read through PRDMSTL1 for the subfile.
type ListRow struct {
	Prd  int64
	Name string
	Pric cobolnum.Dec
	Stck int64
	Disc string
}

// EditResult is the outcome of EDTPRD: indicator 50 and the error indicators 51 to 55.
type EditResult struct {
	Error bool // indicator 50
	Ind   [5]bool
	Msg   string // the D1MSG the edit set; blank when the edit passed (or only set nothing)
}

// Indicator reads indicator 51..55 of the edit.
func (e EditResult) Indicator(n int) bool { return n >= 51 && n <= 55 && e.Ind[n-51] }

// Edit is subroutine EDTPRD. supplierMissing is *IN93 and categoryMissing is *IN94 as
// GETNAM left them.
func Edit(p Product, supplierMissing, categoryMissing bool) EditResult {
	var r EditResult
	fail := func(n int, msg string) {
		r.Error = true
		r.Ind[n-51] = true
		r.Msg = msg
	}
	if p.Name == "" || trimmedBlank(p.Name) { // D1NAME IFEQ *BLANKS
		fail(51, MsgNameRequired)
		return r
	}
	if p.Sup != 0 && supplierMissing {
		fail(52, MsgNoSupplier)
		return r
	}
	if categoryMissing {
		fail(53, MsgNoCategory)
		return r
	}
	if p.Stck < 0 {
		fail(54, MsgNegStock)
		return r
	}
	if p.Onor < 0 {
		fail(55, MsgNegOnOrder)
	}
	return r
}

func trimmedBlank(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != ' ' {
			return false
		}
	}
	return true
}

// CategoryCode is the CODTBL key of GETNAM: MOVE D1CATG to WCAT3 (3 characters), then
// MOVEL WCAT3 to WCODE (10 characters).
func CategoryCode(catg int64) (string, error) {
	n, err := rpgops.NewNumeric(3, 0, itoa(catg))
	if err != nil {
		return "", domainerr.Wrap(domainerr.InvalidArgument, "Category must be -999 to 999", err)
	}
	w3, err := rpgops.NewChar(3, "")
	if err != nil {
		return "", domainerr.Wrap(domainerr.Internal, "category code", err)
	}
	w3 = rpgops.MoveNC(w3, n, false)
	w10, err := rpgops.NewChar(10, "")
	if err != nil {
		return "", domainerr.Wrap(domainerr.Internal, "category code", err)
	}
	return rpgops.MovelCC(w10, w3, false).String(), nil
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }
