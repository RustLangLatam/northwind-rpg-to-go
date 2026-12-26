package domain

import "milton_prism/core/shared/domainerr"

// Error codes of the service (registry prefix NW15). 1xx validation, 2xx domain, 500 internal.
const (
	ErrCodeFieldRange    = "NW15101"
	ErrCodeInvalidState  = "NW15102"
	ErrCodeText          = "NW15103"
	ErrCodeOrderNumber   = "NW15201"
	ErrCodeStockConflict = "NW15202"
	ErrCodeDuplicate     = "NW15203"
	ErrCodeRecordLocked  = "NW15204"
	ErrCodeInternal      = "NW15500"
)

// Failure messages in Failure_Noun_Descriptor form; the detail follows after a colon.
const (
	MsgFieldRange    = "Failure_Field_Out_Of_Range"
	MsgInvalidState  = "Failure_Screen_State_Invalid"
	MsgText          = "Failure_Text_Not_Single_Byte"
	MsgOrderNumber   = "Failure_Order_Number_Exhausted"
	MsgStockConflict = "Failure_Product_Stock_Changed"
	MsgDuplicate     = "Failure_Order_Already_Exists"
	MsgInternal      = "Failure_Internal"
)

func coded(kind domainerr.Kind, code, msg, detail string) error {
	text := code + " " + msg
	if detail != "" {
		text += ": " + detail
	}
	return domainerr.New(kind, text)
}

// FieldRange is the InvalidArgument of a request field outside its PIC range.
func FieldRange(detail string) error {
	return coded(domainerr.InvalidArgument, ErrCodeFieldRange, MsgFieldRange, detail)
}

// InvalidState is the InvalidArgument of a screen state that does not fit the call.
func InvalidState(detail string) error {
	return coded(domainerr.InvalidArgument, ErrCodeInvalidState, MsgInvalidState, detail)
}

// TextNotSingleByte is the InvalidArgument of a character the single-byte fields cannot hold.
func TextNotSingleByte(detail string) error {
	return coded(domainerr.InvalidArgument, ErrCodeText, MsgText, detail)
}

// OrderNumberExhausted is the FailedPrecondition of a full NWNXTORD data area.
func OrderNumberExhausted() error {
	return coded(domainerr.FailedPrecondition, ErrCodeOrderNumber, MsgOrderNumber, "the order number data area has no number left")
}

// StockConflict is the Aborted of a product record another job changed during the write.
func StockConflict() error {
	return coded(domainerr.Aborted, ErrCodeStockConflict, MsgStockConflict, "a product record changed while the order was written; the order was not entered, retry")
}

// Duplicate is the AlreadyExists of a duplicate key on write.
func Duplicate() error {
	return coded(domainerr.AlreadyExists, ErrCodeDuplicate, MsgDuplicate, "the order number is already in use")
}

// Internal is the Internal error with a constant public message.
func Internal(cause error) error {
	return domainerr.Wrap(domainerr.Internal, ErrCodeInternal+" "+MsgInternal, cause)
}

// Unavailable is the Unavailable error of a store that cannot answer.
func Unavailable(cause error) error {
	return domainerr.Wrap(domainerr.Unavailable, "NW15501 Failure_Store_Unavailable", cause)
}
