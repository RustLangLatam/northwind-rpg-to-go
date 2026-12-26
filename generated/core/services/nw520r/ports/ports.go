// Package ports declares what the application needs from the three Db2 files the
// program opens: CUSMST (input), CODTBL (input) and CUSDEM (update, add).
package ports

import "context"

// CustomerReader is CHAIN on CUSMST by CMCUST.
type CustomerReader interface {
	// Name returns CMNAME of the customer; found is false when there is no record.
	Name(ctx context.Context, customer string) (name string, found bool, err error)
}

// CodeTableReader is CHAIN on CODTBL by (CTTYPE, CTCODE).
type CodeTableReader interface {
	// Description returns CTDESC; found is false when there is no record.
	Description(ctx context.Context, tableType, code string) (desc string, found bool, err error)
}

// DemographicStore is the file CUSDEM keyed by (CDCUST, CDTYPE).
type DemographicStore interface {
	// List is SETLL and READE on the customer: the CDTYPE of every record of the
	// customer in key order, at most limit of them.
	List(ctx context.Context, customer string, limit int) ([]string, error)
	// Exists is CHAIN on (customer, typ).
	Exists(ctx context.Context, customer, typ string) (bool, error)
	// Add is WRITE of a record (customer, typ).
	Add(ctx context.Context, customer, typ string) error
	// Remove is DELETE of the record (customer, typ); removed is false when no record
	// has that key.
	Remove(ctx context.Context, customer, typ string) (removed bool, err error)
}
