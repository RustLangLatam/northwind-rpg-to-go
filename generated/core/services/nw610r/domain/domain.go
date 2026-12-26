// Package domain holds the NW610R entities, the RPG field pictures and the domain
// errors. It never imports generated protobuf code.
package domain

import (
	"github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/rpgops"
)

// Sizes taken from the DDS and the RPG source.
const (
	// SflPageSize is SFLPAG of SFLCTL; SflMaxRows is the CABEQ 999 that ends LODSFL.
	SflPageSize = 12
	SflMaxRows  = 999
	// LinPageSize is SFLPAG of LINCTL. ODLIN# is 3P 0: at most 1000 lines per order.
	LinPageSize = 9
	LinMaxRows  = 1000

	CustLen  = 5  // CMCUST, OHCUST, C1CUST
	MsgLen   = 78 // MSGLIN
	CnamLen  = 20 // S1CNAM
	NameLen  = 25 // L1NAME
	ShipName = 40
)

// Pictures of the RPG fields, every one signed as on the host.
var (
	PicOrd     = mustPic(7, 0)  // OHORD#, WORD, S1ORD, D1ORD
	PicLine    = mustPic(3, 0)  // ODLIN#
	PicProduct = mustPic(5, 0)  // ODPRD#
	PicQty     = mustPic(5, 0)  // ODQTY
	PicPrice   = mustPic(9, 2)  // ODPRIC
	PicDisc    = mustPic(3, 2)  // ODDISC
	PicMoney   = mustPic(11, 2) // OHTOTL, WGRS, L1EXT, D1TOT, WSUB, WTOT
	PicFreight = mustPic(7, 2)  // OHFRT
	PicPct     = mustPic(5, 4)  // WPCT
	PicNet     = mustPic(9, 2)  // WNET
	PicDate7   = mustPic(7, 0)  // CYYMMDD
	PicDate6   = mustPic(6, 0)  // MMDDYY
	PicCY      = mustPic(3, 0)  // WCYY
	PicMD      = mustPic(4, 0)  // WMMDD
	PicYY      = mustPic(2, 0)  // WYY
	PicPage    = mustPic(4, 0)  // PAGE
)

func mustPic(digits, scale int) cobolnum.Pic {
	p, err := rpgops.NewPic(digits, scale)
	if err != nil {
		panic("domain: bad picture: " + err.Error())
	}
	return p
}

// OrderHeader is a row of ORDHDR (the columns NW610R and NW620R use).
type OrderHeader struct {
	Order    cobolnum.Dec // OHORD# 7,0
	Customer string       // OHCUST A5
	Ordered  cobolnum.Dec // OHODAT 7,0 CYYMMDD
	Required cobolnum.Dec // OHRDAT
	Shipped  cobolnum.Dec // OHSDAT
	ShipVia  string       // OHSHPV A1
	Freight  cobolnum.Dec // OHFRT 7,2
	ShipName string       // OHSNAM A40
	ShipAddr string       // OHSADR A60
	ShipCity string       // OHSCTY A15
	ShipPost string       // OHSPST A10
	ShipCnty string       // OHSCNT A15
	Total    cobolnum.Dec // OHTOTL 11,2
	Status   string       // OHSTAT A1
}

// OrderLine is a row of ORDDTL.
type OrderLine struct {
	Line     cobolnum.Dec // ODLIN# 3,0
	Product  cobolnum.Dec // ODPRD# 5,0
	Quantity cobolnum.Dec // ODQTY 5,0
	Price    cobolnum.Dec // ODPRIC 9,2
	Discount cobolnum.Dec // ODDISC 3,2
}

// CancelResult is the outcome of CANORD.
type CancelResult int

// The outcomes of CANORD.
const (
	CancelNotFound CancelResult = iota // CHAIN found no order: 'NOT FOUND'
	CancelShipped                      // status S: 'Shipped orders cannot be cancelled'
	CancelDone                         // status set to C
)

// SpooledFile is what the printer produced for one print.
type SpooledFile struct {
	Program  string
	Splfname string
	Records  int
}

// Error constructors. Every public message states the range the source allows.

// InvalidArgument is a request value outside what the program accepts.
func InvalidArgument(code, msg string) error {
	return domainerr.New(domainerr.InvalidArgument, code+": "+msg)
}

// FailedPrecondition is a request the current screen does not allow.
func FailedPrecondition(code, msg string) error {
	return domainerr.New(domainerr.FailedPrecondition, code+": "+msg)
}

// Error codes of the service (NW24 prefix).
const (
	CodeInvalidState     = "NW24101"
	CodeFieldTooLong     = "NW24102"
	CodeInvalidToken     = "NW24103"
	CodeInvalidRows      = "NW24104"
	CodeInvalidKey       = "NW24105"
	CodeInvalidLDA       = "NW24106"
	CodeNotOnScreen      = "NW24201"
	CodeOrderChanged     = "NW24202"
	CodeInvalidCharacter = "NW24107"
	CodeStoreRefused     = "NW24203"
)

// Fit is a character field of n characters filled from s as MOVEL/EVAL does: cut on the
// right, blank padded. Text the host's single-byte CHAR holds beyond ASCII (accented
// letters of the job CCSID) is cut by characters, never by bytes.
func Fit(n int, s string) string {
	if c, err := rpgops.NewChar(n, s); err == nil {
		return c.String()
	}
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	if len(r) == n {
		return string(r)
	}
	pad, err := rpgops.NewChar(n-len(r), "")
	if err != nil {
		return string(r)
	}
	return string(r) + pad.String()
}

// Movel is MOVEL of src into a character field of n characters currently holding cur,
// without the P extender: src is aligned left, a longer src loses its right-hand
// characters, and the characters of cur to the right of src stay as they were.
func Movel(n int, cur, src string) string {
	cur = Fit(n, cur)
	if c, err := rpgops.NewChar(n, cur); err == nil {
		if s, err := rpgops.NewChar(max(len([]rune(src)), 1), src); err == nil && len([]rune(src)) > 0 {
			return rpgops.MovelCC(c, s, false).String()
		}
	}
	r, sr := []rune(cur), []rune(src)
	if len(sr) > n {
		sr = sr[:n]
	}
	copy(r, sr)
	return string(r)
}
