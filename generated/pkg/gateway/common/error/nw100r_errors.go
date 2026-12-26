package message_error

var nw100rErrorMessages = map[string]string{
	// Validation errors (NW11xx)
	"NW1101": "The screen state is not valid. Send back the state of the last response unchanged.",
	"NW1102": "A field is longer than its screen field allows.",
	"NW1103": "The page token is not valid.",
	"NW1104": "The local data area must be at most 1024 single-byte characters.",
	"NW1105": "A changed row is not on the page the page token shows.",
	"NW1106": "The program is waiting for a key on another screen.",
	"NW1107": "The values returned do not belong to the program that was called.",
	"NW1108": "The key is not one of Enter, F3, F6 or F12.",

	// Domain errors (NW12xx)
	"NW1201": "A customer with this number already exists.",
	"NW1202": "A character in the request cannot be stored in the customer file.",
	"NW1203": "The customer record is in use by another job. Try again.",
	"NW1204": "The customer file is not reachable. Try again later.",

	// Internal errors (NW15xx)
	"NW1500": "An unexpected error occurred in customer maintenance.",
}
