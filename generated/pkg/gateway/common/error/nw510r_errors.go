package message_error

var nw510rErrorMessages = map[string]string{
	// Validation errors (NW201xx)
	"NW20101": "The employee number must be from 1 to 99999.",
	"NW20102": "The territory code is at most 10 single-byte characters.",
	"NW20103": "The subfile rows do not match the page.",
	"NW20104": "This key is not enabled on this screen.",
	"NW20105": "The screen state is not valid; start the program again.",
	"NW20106": "The page token is not valid for this employee.",

	// State errors (NW202xx)
	"NW20201": "Another screen of the program is displayed.",
	"NW20202": "The list changed since the page was shown; show it again.",

	// Internal errors (NW205xx)
	"NW20500": "An internal error occurred. Please try again later.",
}
