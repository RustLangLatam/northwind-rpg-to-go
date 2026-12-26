// Package ports holds the interfaces the application needs from the outside world.
package ports

import (
	"context"
	"time"

	"milton_prism/core/services/nw100r/domain"
)

// CustomerRepository is the CUSMST file as NW100R uses it.
type CustomerRepository interface {
	// ListFrom is SETLL on the CUSMSTL1 key (company name) followed by READ: the
	// customers whose status is not 'D', by name from key, equal names in arrival order,
	// at most limit of them.
	ListFrom(ctx context.Context, key string, limit int) ([]domain.Customer, error)
	// Get is CHAIN on CMCUST. The record is returned whatever its status.
	Get(ctx context.Context, cust string) (domain.Customer, bool, error)
	// Insert is WRITE CUSMSTR; a duplicate key is domainerr AlreadyExists.
	Insert(ctx context.Context, c domain.Customer) error
	// UpdateIfUnchanged is UPDATE CUSMSTR of a record read earlier: it writes next only
	// when the stored record still equals read, and reports whether it did.
	UpdateIfUnchanged(ctx context.Context, read, next domain.Customer) (bool, error)
	// Ping is a cheap read for the readiness check.
	Ping(ctx context.Context) error
}

// UserSource gives @USER, the user profile of the PSDS.
type UserSource interface {
	JobUser(ctx context.Context) string
}

// Clock is the source system's local clock.
type Clock interface {
	Now() time.Time
}
