package message_error

var nw620rErrorMessages = map[string]string{
	// Validation errors (NW161xx)
	"NW16101": "The order number must be between 1 and 9999999.",

	// Domain errors (NW162xx)
	"NW16201": "The order data could not be read. Please try again later.",
	"NW16202": "The invoice could not be written. Please try again later.",
	"NW16203": "A stored value could not be printed on the invoice.",

	// Internal errors (NW165xx)
	"NW16500": "An internal invoice error occurred. Please try again later.",
}
