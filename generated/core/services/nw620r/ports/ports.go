// Package ports holds what the invoice use case needs from the outside.
package ports

import (
	"context"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw620r/domain"
	"milton_prism/pkg/rpgops"
)

// CompanyName is IN COMPNM from the data area NWCOMP (40 characters, blank padded).
type CompanyName interface {
	CompanyName(ctx context.Context) (rpgops.Char, error)
}

// Orders reads ORDHDR and ORDDTL.
type Orders interface {
	// Header is CHAIN ORDHDR; found is false when the order does not exist (indicator 90).
	Header(ctx context.Context, order cobolnum.Dec) (h domain.OrderHeader, found bool, err error)
	// Lines is SETLL / READE ORDDTL on the order: its lines in key (ODLIN#) order.
	Lines(ctx context.Context, order cobolnum.Dec) ([]domain.OrderLine, error)
}

// Customers is CHAIN CUSMST.
type Customers interface {
	// CustomerName is CMNAME of the customer; found is false when the customer does not exist.
	CustomerName(ctx context.Context, customer rpgops.Char) (name rpgops.Char, found bool, err error)
}

// Products is CHAIN PRDMST.
type Products interface {
	// ProductName is PMNAME of the product; found is false when the product does not exist.
	ProductName(ctx context.Context, product cobolnum.Dec) (name rpgops.Char, found bool, err error)
}

// InvoiceOutput receives the printed document (the spooled file NWINVOICE).
type InvoiceOutput interface {
	Write(ctx context.Context, order cobolnum.Dec, document []byte) error
}
