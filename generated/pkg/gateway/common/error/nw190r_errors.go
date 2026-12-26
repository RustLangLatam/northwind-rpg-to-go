package message_error

var nw190rErrorMessages = map[string]string{
	// Validation errors (NW211xx)
	"NW21101": "The starting name must be at most 20 characters.",
	"NW21102": "The customer number parameter must be at most 5 characters.",
	"NW21103": "A subfile row sent is not on the page it belongs to.",
	"NW21104": "The page token is not valid. Use the token of the last response.",
	"NW21105": "The screen state is not valid. Send back the state of the last response.",

	// Availability errors (NW212xx)
	"NW21201": "The customer file is not available right now. Please try again later.",

	// Internal errors (NW215xx)
	"NW21500": "An internal error occurred. Please try again later.",
}
