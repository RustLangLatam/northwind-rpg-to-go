// Package ports declares what the application needs from the files NW510R opens.
package ports

import "context"

// Repository is the data the program reads and writes: EMPMST and CODTBL (input),
// EMPTER (update, add).
type Repository interface {
	// EmployeeLastName is CHAIN PEMP EMPMST: EMLNAM and whether the record exists.
	EmployeeLastName(ctx context.Context, pemp int32) (name string, found bool, err error)
	// Territories is SETLL/READE LNKKEY EMPTER: the ETTERR of every record of the
	// employee, in key order.
	Territories(ctx context.Context, pemp int32) ([]string, error)
	// CodeDescription is CHAIN CTKEY CODTBL: CTDESC of (typ, code) and whether it exists.
	CodeDescription(ctx context.Context, typ, code string) (desc string, found bool, err error)
	// HasTerritory is CHAIN LNKKY2 EMPTER: whether (pemp, code) exists.
	HasTerritory(ctx context.Context, pemp int32, code string) (bool, error)
	// AddTerritory is WRITE EMPTERR. A duplicate key is a domainerr.AlreadyExists.
	AddTerritory(ctx context.Context, pemp int32, code string) error
	// RemoveTerritory is DELETE EMPTERR of (pemp, code): whether a record was deleted.
	RemoveTerritory(ctx context.Context, pemp int32, code string) (bool, error)
}
