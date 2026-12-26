package message_error

var nw490rErrorMessages = map[string]string{
	// Validation errors (NW231xx)
	"NW23101": "The starting name must be at most 20 characters.",
	"NW23102": "The product parameter must be between -99999 and 99999.",
	"NW23103": "A submitted row is not on the page named by the page token.",
	"NW23104": "A row option must be at most 1 character.",
	"NW23105": "The screen state or page token is not valid.",

	// Domain errors (NW232xx)
	"NW23201": "The product list is too large for the database settings.",

	// Internal errors (NW235xx)
	"NW23500": "An internal product selection error occurred. Please try again later.",
}
