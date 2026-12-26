package domain

import (
	"fmt"

	"milton_prism/core/shared/domainerr"
)

// Error codes of this service (prefix NW18). The public message of every error follows
// Failure_Noun_Descriptor; the code travels in the gateway table
// (pkg/gateway/common/error/nw520r_errors.go).
const (
	ErrCodeInvalidCustomer = "NW18101"
	ErrCodeInvalidField    = "NW18102"
	ErrCodeStateMismatch   = "NW18103"
	ErrCodeWrongScreen     = "NW18201"
	ErrCodeAlreadyExists   = "NW18202"
	ErrCodeStoreDown       = "NW18501"
	ErrCodeText            = "NW18502"
)

// Public messages.
const (
	MsgInvalidCustomer = "Failure_Customer_Invalid"
	MsgInvalidField    = "Failure_Field_Invalid"
	MsgStateMismatch   = "Failure_Screen_State_Mismatch"
	MsgWrongScreen     = "Failure_Screen_Not_Active"
	MsgAlreadyExists   = "Failure_Type_Already_Exists"
	MsgStoreDown       = "Failure_Store_Unavailable"
	MsgText            = "Failure_Text_Not_Single_Byte"
)

// ErrInvalidCustomer: PCUST is longer than its 5 characters or not single-byte text.
func ErrInvalidCustomer() error {
	return domainerr.New(domainerr.InvalidArgument, fmt.Sprintf("%s: PCUST must be 0 to %d single-byte characters", MsgInvalidCustomer, CustomerLen))
}

// ErrInvalidField: a request field is longer than its DDS length (len=) or not
// single-byte text.
func ErrInvalidField(field string, max int) error {
	return domainerr.New(domainerr.InvalidArgument, fmt.Sprintf("%s: %s must be 0 to %d single-byte characters", MsgInvalidField, field, max))
}

// ErrStateMismatch: the sealed state belongs to another customer than the request names.
func ErrStateMismatch() error { return domainerr.New(domainerr.InvalidArgument, MsgStateMismatch) }

// ErrWrongScreen: the call is a key on a format the program is not showing.
func ErrWrongScreen() error { return domainerr.New(domainerr.FailedPrecondition, MsgWrongScreen) }

// ErrAlreadyExists: the CUSDEM key was written by another job meanwhile.
func ErrAlreadyExists(cause error) error {
	return domainerr.Wrap(domainerr.AlreadyExists, MsgAlreadyExists, cause)
}

// ErrStoreDown wraps a store failure that a retry may fix.
func ErrStoreDown(cause error) error {
	return domainerr.Wrap(domainerr.Unavailable, MsgStoreDown, cause)
}

// ErrText: stored text outside the single-byte range the RPG fields hold.
func ErrText(cause error) error {
	return domainerr.Wrap(domainerr.FailedPrecondition, MsgText, cause)
}
