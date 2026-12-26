// Package ports holds the interfaces the application depends on.
package ports

import (
	"context"

	"milton_prism/core/services/nw190r/domain"
)

// CustomerRepository reads CUSMSTL1 (customers by company name).
type CustomerRepository interface {
	// ListFrom is SETLL at pos followed by READ until end of file or limit records, in
	// key order (equal names in arrival order).
	ListFrom(ctx context.Context, pos string, limit int) ([]domain.Customer, error)
	// Ping is a cheap read that proves the store answers.
	Ping(ctx context.Context) error
}
