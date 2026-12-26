// Package ports declares what the NW200R application needs from the files it reads
// and writes (EMPMST, EMPMST1/EMPMST2 access paths and EMPNOT).
package ports

import (
	"context"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw200r/domain"
)

// Employees is the persistence port of the program.
type Employees interface {
	// Get is CHAIN by employee number (EMPMST and EMPMST2 alike). found is false for
	// the "not found" resulting indicator.
	Get(ctx context.Context, emp cobolnum.Dec) (rec domain.Employee, found bool, err error)
	// Highest is SETGT *HIVAL followed by READP: the record with the highest number.
	Highest(ctx context.Context) (rec domain.Employee, found bool, err error)
	// Page is SETLL pos on EMPMST1 (last-name order) and the READs of LODPAG: it
	// skips the skip records already consumed from that position and returns up to
	// count more. eof is true when a READ hit the end of the file.
	Page(ctx context.Context, pos string, skip, count int) (rows []domain.ListRow, eof bool, err error)
	// Insert is WRITE EMPMSTR. A duplicate key is domainerr.AlreadyExists.
	Insert(ctx context.Context, rec domain.Employee) error
	// UpdateIfUnchanged is UPDATE EMPMSTR of the record read as orig: it writes only if
	// the stored record still equals orig. false means another job changed or deleted it.
	UpdateIfUnchanged(ctx context.Context, orig, upd domain.Employee) (bool, error)
	// DeleteIfUnchanged is DELETE EMPMSTR of the record read as orig, with the same rule.
	DeleteIfUnchanged(ctx context.Context, orig domain.Employee) (bool, error)
	// Notes is SETLL/READE on EMPNOT: the first n lines of the employee in sequence order.
	Notes(ctx context.Context, emp cobolnum.Dec, n int) ([]domain.Note, error)
	// ReplaceNotes deletes every EMPNOT line of the employee and writes lines.
	ReplaceNotes(ctx context.Context, emp cobolnum.Dec, lines []domain.Note) error
	// Ping is a cheap read for the readiness check.
	Ping(ctx context.Context) error
}
