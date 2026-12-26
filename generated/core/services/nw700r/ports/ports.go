// Package ports declares what the NW700R application needs from the outside world.
package ports

import (
	"context"
	"time"

	"milton_prism/core/services/nw700r/domain"
)

// CustomerRepository reads the primary file CUSMSTL2.
type CustomerRepository interface {
	// ListByCountryCityCustomer returns every customer in the key order of CUSMSTL2:
	// CMCNTY, CMCITY, CMCUST (EBCDIC order, as the host sorts).
	ListByCountryCityCustomer(ctx context.Context) ([]domain.Customer, error)
}

// TextCollator compares character fields as the job does: under the CCSID's EBCDIC
// order, equal under blank padding. It returns -1, 0 or +1, or an error for a character
// the CCSID cannot represent.
type TextCollator interface {
	Compare(a, b string) (int, error)
}

// ReportWriter delivers the printed report (the spooled file of QSYSPRT).
type ReportWriter interface {
	// Write stores the report. The records are exactly the 132-character print lines.
	Write(ctx context.Context, records []domain.Record) error
}

// Clock is the business clock of the source system (svcruntime.Clock).
type Clock interface {
	Now() time.Time
}
