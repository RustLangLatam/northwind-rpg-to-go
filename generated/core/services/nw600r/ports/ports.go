package ports

import (
	"context"

	"milton_prism/core/services/nw600r/domain"
)

// Repository reads and writes the order tables. Every lookup returns found=false for a
// CHAIN that finds no record, which is not an error.
type Repository interface {
	// Customer is CHAIN of CUSMST by CMCUST.
	Customer(ctx context.Context, key string) (domain.Customer, bool, error)
	// Employee is CHAIN of EMPMST by EMEMP#.
	Employee(ctx context.Context, number domain.Dec) (domain.Employee, bool, error)
	// ShipVia is CHAIN of CODTBL by ('SHP', code); it returns CTDESC.
	ShipVia(ctx context.Context, code string) (string, bool, error)
	// Product is CHAIN of PRDMST by PMPRD#.
	Product(ctx context.Context, number domain.Dec) (domain.Product, bool, error)
	// NextOrder is IN *LOCK, ADD 1 and OUT of the NWNXTORD data area; it returns the
	// value of the field after the ADD.
	NextOrder(ctx context.Context) (domain.Dec, error)
	// Write runs fn as one unit of work under the configured commit mode.
	Write(ctx context.Context, fn func(UnitOfWork) error) error
	// Invoice reads what NW620R reads for one order; found=false when ORDHDR has no
	// record of it.
	Invoice(ctx context.Context, order domain.Dec) (domain.InvoiceData, bool, error)
}

// UnitOfWork is the writes of WRTORD.
type UnitOfWork interface {
	// InsertHeader is WRITE ORDHDRR.
	InsertHeader(ctx context.Context, h domain.OrderHeader) error
	// InsertLine is WRITE ORDDTLR.
	InsertLine(ctx context.Context, l domain.OrderLine) error
	// Product is the CHAIN of PRDMST that locks the record for UPDATE.
	Product(ctx context.Context, number domain.Dec) (domain.Product, bool, error)
	// UpdateStock is UPDATE PRDMSTR with a new PMSTCK. It reports false when the record
	// no longer holds old (another job changed it): nothing is written then.
	UpdateStock(ctx context.Context, number, old, stock domain.Dec) (bool, error)
}

// InvoicePrinter is the print of CALL NW620C: it renders the invoice of an order into
// the spooled file.
type InvoicePrinter interface {
	// Print writes the invoice. It returns no spooled file when nothing was printed.
	Print(ctx context.Context, order domain.Dec) ([]domain.Spool, error)
}
