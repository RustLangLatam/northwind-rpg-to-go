// Package ports declares what the application needs from the outside.
package ports

import (
	"context"

	"milton_prism/core/services/nw490r/domain"
)

// ProductRepository reads the logical file PRDMSTL1 (products by name).
type ProductRepository interface {
	// ReadFrom is SETLL on the 40-character key made of pos followed by READ until end of
	// file or limit records: records with PMNAME at or after the key, in name order, equal
	// names in arrival order.
	ReadFrom(ctx context.Context, pos string, limit int) ([]domain.ProductRow, error)
}
