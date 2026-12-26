package domain

import "milton_prism/core/shared/domainerr"

// Error codes (prefix NW14): 1xx validation, 2xx domain, 500 internal.
const (
	CodeInvalidPtype  = "NW14101"
	CodeInvalidField  = "NW14102"
	CodeInvalidKey    = "NW14103"
	CodeInvalidState  = "NW14104"
	CodeWrongScreen   = "NW14201"
	CodeAlreadyExists = "NW14202"
	CodeInternal      = "NW14500"
)

// Public messages: Failure_Noun_Descriptor.
const (
	MsgWrongScreen = "NW14201: Failure_Screen_Not_Shown: the call is not for the screen the program shows now"
	MsgExists      = "NW14202: Failure_Code_Already_Exists"
)

// InvalidArgument returns an InvalidArgument error with the NW14 code in its message.
func InvalidArgument(code, msg string) error {
	return domainerr.New(domainerr.InvalidArgument, code+": "+msg)
}

// WrongScreen is returned when a call does not match the screen the sealed state shows.
func WrongScreen() error { return domainerr.New(domainerr.FailedPrecondition, MsgWrongScreen) }

// ErrExists is returned by a repository insert of a code that exists.
var ErrExists = domainerr.New(domainerr.AlreadyExists, MsgExists)
