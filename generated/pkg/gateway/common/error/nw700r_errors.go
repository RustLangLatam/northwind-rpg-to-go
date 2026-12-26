package message_error

var nw700rErrorMessages = map[string]string{
	// Domain errors (NW172xx)
	"NW17201": "The customer store is not available. Please try again later.",
	"NW17202": "The customer file is larger than one report run can read.",
	"NW17203": "A customer value holds a character the job CCSID cannot represent.",
	"NW17204": "The customer list could not be written to its output target.",

	// Internal errors (NW17500)
	"NW17500": "An internal customer list error occurred. Please try again later.",
}
