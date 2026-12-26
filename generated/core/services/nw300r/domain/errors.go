package domain

import "milton_prism/core/shared/domainerr"

// Error codes of the service (prefix NW25): 1xx validation, 2xx domain, 5xx internal.
const (
	CodeFieldTooLong     = "NW25101"
	CodeKeyNotAvailable  = "NW25102"
	CodeBadState         = "NW25103"
	CodeSupplierRange    = "NW25104"
	CodeRowsMismatch     = "NW25105"
	CodeWrongScreen      = "NW25106"
	CodeNotRepresentable = "NW25107"
	CodeAlreadyExists    = "NW25201"
	CodeInternal         = "NW25500"
)

// Invalid is an InvalidArgument error that carries its service code in the public text.
func Invalid(code, msg string) error {
	return domainerr.New(domainerr.InvalidArgument, code+": "+msg)
}

// Precondition is a FailedPrecondition error with its service code.
func Precondition(code, msg string) error {
	return domainerr.New(domainerr.FailedPrecondition, code+": "+msg)
}

// ErrSupplierExists is a WRITE of a supplier number that is already on file.
func ErrSupplierExists(cause error) error {
	return domainerr.Wrap(domainerr.AlreadyExists, CodeAlreadyExists+": the supplier number is already on file (range 0 to 99999)", cause)
}
