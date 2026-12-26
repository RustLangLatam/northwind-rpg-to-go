package domain

import "milton_prism/core/shared/domainerr"

// Error codes of the service (prefix NW20). 1xx validation, 2xx state, 5xx internal.
const (
	CodeInvalidEmployee = "NW20101"
	CodeInvalidCode     = "NW20102"
	CodeInvalidRows     = "NW20103"
	CodeInvalidKey      = "NW20104"
	CodeInvalidState    = "NW20105"
	CodeInvalidToken    = "NW20106"
	CodeWrongScreen     = "NW20201"
	CodeListChanged     = "NW20202"
	CodeInternal        = "NW20500"
)

// Invalid is an InvalidArgument error carrying the service code.
func Invalid(code, msg string) error {
	return domainerr.New(domainerr.InvalidArgument, code+": "+msg)
}

// Precondition is a FailedPrecondition error carrying the service code.
func Precondition(code, msg string) error {
	return domainerr.New(domainerr.FailedPrecondition, code+": "+msg)
}

// Conflict is an Aborted error carrying the service code.
func Conflict(code, msg string) error {
	return domainerr.New(domainerr.Aborted, code+": "+msg)
}
