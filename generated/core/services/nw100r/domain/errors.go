package domain

import (
	"fmt"

	"milton_prism/core/shared/domainerr"
)

// Error codes: NW1 prefix, 1xx validation, 2xx domain, 500 internal.
const (
	CodeInvalidScreenState = "NW1101"
	CodeFieldTooLong       = "NW1102"
	CodeInvalidPageToken   = "NW1103"
	CodeInvalidLda         = "NW1104"
	CodeUnknownSubfileRow  = "NW1105"
	CodeWrongScreen        = "NW1106"
	CodeInvalidCallReturn  = "NW1107"
	CodeUnknownKey         = "NW1108"
	CodeAlreadyExists      = "NW1201"
	CodeNotRepresentable   = "NW1202"
	CodeInternal           = "NW1500"
)

func coded(kind domainerr.Kind, code, name, detail string) error {
	msg := fmt.Sprintf("%s %s", code, name)
	if detail != "" {
		msg += ": " + detail
	}
	return domainerr.New(kind, msg)
}

// ErrInvalidScreenState is a screen_state that this service did not seal or that was edited.
func ErrInvalidScreenState() error {
	return coded(domainerr.InvalidArgument, CodeInvalidScreenState, "Failure_Invalid_Screen_State", "send back the screen_state of the last response unchanged")
}

// ErrFieldTooLong is a screen field longer than its DDS length.
func ErrFieldTooLong(field string, length int) error {
	return coded(domainerr.InvalidArgument, CodeFieldTooLong, "Failure_Field_Too_Long",
		fmt.Sprintf("%s holds 0 to %d characters", field, length))
}

// ErrInvalidPageToken is a page token that was not sealed by this service.
func ErrInvalidPageToken() error {
	return coded(domainerr.InvalidArgument, CodeInvalidPageToken, "Failure_Invalid_Page_Token", "use the page_token or next_page_token of a response")
}

// ErrInvalidLda is an *LDA longer than 1024 characters.
func ErrInvalidLda() error {
	return coded(domainerr.InvalidArgument, CodeInvalidLda, "Failure_Invalid_Lda", "lda holds 0 to 1024 characters")
}

// ErrUnknownSubfileRow is a changed row that is not on the page the token names.
func ErrUnknownSubfileRow() error {
	return coded(domainerr.InvalidArgument, CodeUnknownSubfileRow, "Failure_Unknown_Subfile_Row", "s1cust must name a row of the page the page_token shows")
}

// ErrWrongScreen is a key sent to a format the program is not waiting on.
func ErrWrongScreen(want string) error {
	return coded(domainerr.FailedPrecondition, CodeWrongScreen, "Failure_Wrong_Screen", "the program is waiting for a key on "+want)
}

// ErrInvalidCallReturn is a Resume whose returned parameters are not those of the open CALL.
func ErrInvalidCallReturn() error {
	return coded(domainerr.InvalidArgument, CodeInvalidCallReturn, "Failure_Invalid_Call_Return", "returned must carry the program the call opened")
}

// ErrCustomerExists is a WRITE that met a duplicate key.
func ErrCustomerExists() error {
	return coded(domainerr.AlreadyExists, CodeAlreadyExists, "Failure_Customer_Already_Exists", "")
}

// ErrNotRepresentable is a character the job CCSID cannot hold.
func ErrNotRepresentable() error {
	return coded(domainerr.InvalidArgument, CodeNotRepresentable, "Failure_Text_Not_Representable", "a character of the request cannot be stored in the file's CCSID")
}

// ErrUnknownKey is a key the display file does not declare.
func ErrUnknownKey() error {
	return coded(domainerr.InvalidArgument, CodeUnknownKey, "Failure_Unknown_Key", "key is Enter, CF03, CF06 or CF12")
}
