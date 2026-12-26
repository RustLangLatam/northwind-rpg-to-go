package message_error

var nw610rErrorMessages = map[string]string{
	// Validation errors (NW241xx)
	"NW24101": "The screen state is not one this service issued, or it was changed. Start the order inquiry again.",
	"NW24102": "A field is longer than its screen field allows.",
	"NW24103": "The page token is not one this service issued for this subfile.",
	"NW24104": "The subfile rows sent do not match the page the token names.",
	"NW24105": "This command key is not active on the current screen.",
	"NW24106": "The local data area is longer than 1024 characters.",
	"NW24107": "A character is not valid for the column's character set.",

	// Domain errors (NW242xx)
	"NW24201": "The key was sent for a screen that is not on display. Send it on the screen the program is waiting on.",
	"NW24202": "The order was changed by another job. Retry the request.",
	"NW24203": "The read is larger than the store allows.",

	// Internal errors (NW24500)
	"NW24500": "An internal error occurred in the order inquiry.",
}
