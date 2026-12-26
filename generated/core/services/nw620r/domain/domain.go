// Package domain holds the invoice data of NW620R as RPG fields: character fields are
// rpgops.Char and numeric fields are cobolnum.Dec of the field's own picture.
package domain

import (
	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/pkg/rpgops"
)

// Field sizes of the files NW620R reads (DDS).
const (
	CustomerLen    = 5
	CustomerNameLn = 40
	CompanyLen     = 40
	ProductNameLen = 40
	ShipNameLen    = 40
	ShipAddrLen    = 60
	ShipCityLen    = 15
	ShipPostalLen  = 10
	ShipCountryLen = 15

	MaxOrder = 9999999 // PORD is 7,0
	MaxLines = 1000    // ODLIN# is 3,0: at most 1000 lines per order
)

// OrderHeader is the ORDHDR record the program prints.
type OrderHeader struct {
	Order       cobolnum.Dec // OHORD# 7,0
	Customer    rpgops.Char  // OHCUST 5
	OrderDate   cobolnum.Dec // OHODAT 7,0 CYYMMDD
	Freight     cobolnum.Dec // OHFRT 7,2
	ShipName    rpgops.Char  // OHSNAM 40
	ShipAddress rpgops.Char  // OHSADR 60
	ShipCity    rpgops.Char  // OHSCTY 15
	ShipPostal  rpgops.Char  // OHSPST 10
	ShipCountry rpgops.Char  // OHSCNT 15
}

// OrderLine is the ORDDTL record the program prints.
type OrderLine struct {
	Line     cobolnum.Dec // ODLIN# 3,0
	Product  cobolnum.Dec // ODPRD# 5,0
	Quantity cobolnum.Dec // ODQTY 5,0
	Price    cobolnum.Dec // ODPRIC 9,2
	Discount cobolnum.Dec // ODDISC 3,2
}

// Statuses of a call.
const (
	StatusPrinted       = "PRINTED"
	StatusOrderNotFound = "ORDER_NOT_FOUND"
)
