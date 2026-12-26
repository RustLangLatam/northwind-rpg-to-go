// Package ports declares what the application needs from the outside world.
package ports

import (
	"context"

	"milton_prism/core/services/nw400r/domain"
)

// Products is the file access of NW400R: PRDMST (UF A), PRDMSTL1 (IF, by name),
// SUPMST (IF) and CODTBL (IF).
type Products interface {
	// Page reads up to n records of PRDMSTL1 after skipping skip records from the
	// position of SETLL posKey (first record whose name is not below posKey).
	Page(ctx context.Context, posKey string, skip, n int) ([]domain.ListRow, error)
	// Get is CHAIN PRDMSTR by product number; found false is the not-found indicator.
	Get(ctx context.Context, prd int64) (p domain.Product, found bool, err error)
	// Insert is WRITE PRDMSTR.
	Insert(ctx context.Context, p domain.Product) error
	// Update is UPDATE PRDMSTR, written only when the record is still the image shown;
	// changed false means another job changed or deleted it.
	Update(ctx context.Context, shown, p domain.Product) (changed bool, err error)
	// Delete is DELETE PRDMSTR with the same optimistic rule as Update.
	Delete(ctx context.Context, shown domain.Product) (deleted bool, err error)
	// SupplierName is CHAIN SUPMSTR; found false is *IN93.
	SupplierName(ctx context.Context, sup int64) (name string, found bool, err error)
	// CategoryDesc is CHAIN CODTBLR with key CAT and code; found false is *IN94.
	CategoryDesc(ctx context.Context, code string) (desc string, found bool, err error)
	// Ping checks that the datastore answers.
	Ping(ctx context.Context) error
	// CCSID is the CCSID character keys of PMNAME are ordered and compared under.
	CCSID() int
}

// ProductCounter is data area NWNXTPRD.
type ProductCounter interface {
	// Peek is IN NXTPRD for the add screen: the value, with no lock held across the screen.
	Peek(ctx context.Context) (int64, error)
	// Next is ADD 1 and OUT NXTPRD: one increment, at the OUT site.
	Next(ctx context.Context) (int64, error)
}
