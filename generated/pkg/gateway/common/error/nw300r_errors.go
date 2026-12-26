package message_error

var nw300rErrorMessages = map[string]string{
	// Validation errors (NW251xx)
	"NW25101": "A field is longer than the screen field allows.",
	"NW25102": "That function key is not available on this screen.",
	"NW25103": "The screen state or page token is not valid; start the program again.",
	"NW25104": "A supplier number must be between 0 and 99999.",
	"NW25105": "The page changed since it was shown; request the page again.",
	"NW25106": "The request does not belong to the screen the program is showing.",
	"NW25107": "A character in the request cannot be stored in the database code page.",

	// Domain errors (NW252xx)
	"NW25201": "A supplier with that number already exists.",

	// Internal errors (NW255xx)
	"NW25500": "An internal supplier maintenance error occurred. Please try again later.",
}
