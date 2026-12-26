package domain

import "milton_prism/core/shared/domainerr"

// Error codes of this service (prefix NW17). The caller-visible texts are in
// pkg/gateway/common/error/nw700r_errors.go.
const (
	CodeStoreUnavailable   = "NW17201"
	CodeRowCapReached      = "NW17202"
	CodeTextNotInCCSID     = "NW17203"
	CodeReportNotWritten   = "NW17204"
	CodeInternal           = "NW17500"
	msgStoreUnavailable    = "Customer_Store_Unavailable"
	msgRowCapReached       = "Customer_List_TooLarge"
	msgTextNotInCCSID      = "Customer_Text_NotRepresentable"
	msgReportNotWritten    = "Report_Output_Unavailable"
	msgReportLayoutInvalid = "Report_Layout_Invalid"
)

// ErrStoreUnavailable: CUSMST cannot be read now.
func ErrStoreUnavailable(cause error) error {
	return domainerr.Wrap(domainerr.Unavailable, msgStoreUnavailable, cause)
}

// ErrRowCapReached: CUSMST has more rows than the store's row cap lets one read return.
func ErrRowCapReached(cause error) error {
	return domainerr.Wrap(domainerr.ResourceExhausted, msgRowCapReached, cause)
}

// ErrTextNotInCCSID: a customer value holds a character the job CCSID cannot represent.
func ErrTextNotInCCSID(cause error) error {
	return domainerr.Wrap(domainerr.InvalidArgument, msgTextNotInCCSID, cause)
}

// ErrReportNotWritten: the spool target refused the report.
func ErrReportNotWritten(cause error) error {
	return domainerr.Wrap(domainerr.Unavailable, msgReportNotWritten, cause)
}

// ErrReportLayout: a print field does not fit the 132-column line (a defect of the
// layout, never of the caller).
func ErrReportLayout(cause error) error {
	return domainerr.Wrap(domainerr.Internal, msgReportLayoutInvalid, cause)
}
