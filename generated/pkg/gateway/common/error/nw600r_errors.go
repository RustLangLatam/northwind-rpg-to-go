package message_error

var nw600rErrorMessages = map[string]string{
	"NW15101": "A value on the screen is outside the range its field allows.",
	"NW15102": "The screen state does not belong to this screen. Start the order entry again.",
	"NW15103": "The text contains a character the order entry cannot store.",
	"NW15201": "No order number is left. Contact the administrator.",
	"NW15202": "A product changed while the order was written, so the order was not entered. Try again.",
	"NW15203": "This order number is already in use.",
	"NW15204": "A record is locked by another user. Try again.",
	"NW15500": "The order entry failed. Try again later.",
	"NW15501": "The order database is not available. Try again later.",
}
