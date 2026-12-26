// Package ports holds the interfaces the application needs from the outside world.
package ports

import (
	"context"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw300r/domain"
)

// SupplierRepository is the SUPMST file as NW300R uses it.
type SupplierRepository interface {
	// ListByName is SETLL pos on SUPMSTL1 followed by READs: up to limit entries whose
	// name is at or after pos, in name order (EBCDIC), equal names in arrival order.
	// An empty pos starts at the first record.
	ListByName(ctx context.Context, pos string, limit int) ([]domain.ListEntry, error)
	// Get is CHAIN by supplier number; found is false for no record.
	Get(ctx context.Context, sup cobolnum.Dec) (rec domain.Supplier, found bool, err error)
	// Last is SETGT *HIVAL then READP: the record with the highest number.
	Last(ctx context.Context) (sup cobolnum.Dec, found bool, err error)
	// Insert is WRITE SUPMSTR; a number already on file is domainerr AlreadyExists.
	Insert(ctx context.Context, rec domain.Supplier) error
	// Update is UPDATE SUPMSTR guarded by the image the screen showed: it reports whether
	// a row still matched that image (false: another job changed or deleted it).
	Update(ctx context.Context, was, now domain.Supplier) (matched bool, err error)
	// Delete is DELETE SUPMSTR guarded the same way.
	Delete(ctx context.Context, was domain.Supplier) (matched bool, err error)
	// Ping is a cheap read for the readiness probe.
	Ping(ctx context.Context) error
}
