package domain

import "milton_prism/core/shared/domainerr"

// Error codes of the service, with the prefix the registry assigned (NW16).
const (
	CodeOrderOutOfRange = "NW16101"
	CodeStoreFailure    = "NW16201"
	CodeOutputFailure   = "NW16202"
	CodeDataFailure     = "NW16203"
	CodeInternal        = "NW16500"
)

// ErrOrderOutOfRange is the validation failure of PORD (7,0, a positive key).
func ErrOrderOutOfRange() error {
	return domainerr.New(domainerr.InvalidArgument, CodeOrderOutOfRange+" Failure_Order_Out_Of_Range: pord must be 1 to 9999999")
}

// ErrStore wraps a failed Db2 or data area read.
func ErrStore(cause error) error {
	return domainerr.Wrap(domainerr.Unavailable, CodeStoreFailure+" Failure_Store_Unavailable", cause)
}

// ErrOutput wraps a failed write of the printed document.
func ErrOutput(cause error) error {
	return domainerr.Wrap(domainerr.Unavailable, CodeOutputFailure+" Failure_Output_Unavailable", cause)
}

// ErrData wraps a value the program cannot hold (a stored value that is not a field of
// its declared shape).
func ErrData(cause error) error {
	return domainerr.Wrap(domainerr.Internal, CodeDataFailure+" Failure_Data_Not_Representable", cause)
}
