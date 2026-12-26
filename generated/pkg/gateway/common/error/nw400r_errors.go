package message_error

var nw400rErrorMessages = map[string]string{
	// Validation errors (NW221)
	"NW22101": "A screen field is outside the range or length of its field in the program.",
	"NW22102": "The screen state or page token was not issued by this service or was changed.",
	// Domain errors (NW222)
	"NW22201": "The product was not found.",
	"NW22202": "The product number already exists.",
	"NW22203": "The program is waiting at a different screen format.",
	// Internal errors (NW225)
	"NW22500": "An internal NW400R error occurred. Please try again later.",
}
