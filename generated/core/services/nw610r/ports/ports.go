// Package ports holds the interfaces the application needs from the outside world.
package ports

import (
	"context"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw610r/domain"
)

// OrderRepository is the existing Db2 schema (ORDHDR, ORDDTL, CUSMST, PRDMST) as NW610R
// and the NW620R invoice print use it.
type OrderRepository interface {
	// ListOrders reads ORDHDR in the order LODSFL reads it, at most limit rows: every
	// order by order number ascending when all is true, else the orders of customer by
	// order number descending (logical file ORDHDRL1).
	ListOrders(ctx context.Context, customer string, all bool, limit int) ([]domain.OrderHeader, error)
	// GetOrder is CHAIN ORDHDR by order number.
	GetOrder(ctx context.Context, order cobolnum.Dec) (domain.OrderHeader, bool, error)
	// OrderLines is SETLL/READE ORDDTL by order number, in line order.
	OrderLines(ctx context.Context, order cobolnum.Dec) ([]domain.OrderLine, error)
	// CustomerName is CHAIN CUSMST: CMNAME (A40) and whether the customer exists.
	CustomerName(ctx context.Context, customer string) (string, bool, error)
	// ProductName is CHAIN PRDMST: PMNAME (A40) and whether the product exists.
	ProductName(ctx context.Context, product cobolnum.Dec) (string, bool, error)
	// CancelOrder is CANORD: CHAIN ORDHDR, refuse a shipped order, set status C.
	CancelOrder(ctx context.Context, order cobolnum.Dec) (domain.CancelResult, error)
	// CompanyName is IN COMPNM of data area NWCOMP (A40).
	CompanyName(ctx context.Context) (string, error)
	// Ping reports whether the store is connected and answers (readiness).
	Ping(ctx context.Context) error
}

// SpoolWriter is the printer: it stores one spooled file.
type SpoolWriter interface {
	// Write stores content as the spooled file splfname of order and returns the file name.
	Write(ctx context.Context, splfname, order string, content []byte) (string, error)
}
