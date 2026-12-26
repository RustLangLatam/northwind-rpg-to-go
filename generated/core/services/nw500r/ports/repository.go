// Package ports holds the interfaces the application depends on.
package ports

import (
	"context"

	"milton_prism/core/services/nw500r/domain"
)

// CodeRepository is the CODTBL file (keyed by CTTYPE, CTCODE).
type CodeRepository interface {
	// ListByType reads the records of one table type in key order (SETLL, READE), at most limit.
	ListByType(ctx context.Context, typ string, limit int) ([]domain.Code, error)
	// Get is CHAIN by (type, code); found is false on no record.
	Get(ctx context.Context, typ, code string) (rec domain.Code, found bool, err error)
	// Insert is WRITE; a duplicate key is domain.ErrExists.
	Insert(ctx context.Context, rec domain.Code) error
	// UpdateIfUnchanged rewrites the three data columns of orig's record when the record still
	// holds orig's values (optimistic UPDATE). It returns the rows affected.
	UpdateIfUnchanged(ctx context.Context, orig domain.Code, desc, alt1, alt2 string) (int64, error)
	// Delete is DELETE by key; it returns the rows affected.
	Delete(ctx context.Context, typ, code string) (int64, error)
	// Ping is a cheap read for readiness.
	Ping(ctx context.Context) error
}
