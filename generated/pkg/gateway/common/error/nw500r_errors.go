package message_error

var nw500rErrorMessages = map[string]string{
	// Validation errors (NW141xx)
	"NW14101": "The table type must be at most 3 characters.",
	"NW14102": "A field is too long or holds a character the host cannot store.",
	"NW14103": "That function key is not valid on this screen.",
	"NW14104": "The screen state is not valid. Start the screen again.",

	// Domain errors (NW142xx)
	"NW14201": "That call is not for the screen the program shows now.",
	"NW14202": "The code already exists.",

	// Internal errors (NW145xx)
	"NW14500": "An internal error occurred. Please try again later.",
}
