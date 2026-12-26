package message_error

// nw200rErrorMessages are the friendly texts of the NW19 codes. NW200R reports its
// failures through gRPC status codes (domainerr kinds), so the table holds the codes a
// gateway may meet.
var nw200rErrorMessages = map[string]string{
	"NW19101": "A field of the request is outside the range its record field allows.",
	"NW19102": "The screen state sent with the request is missing or was changed.",
	"NW19201": "The employee was not found.",
	"NW19202": "The employee number is already used.",
	"NW19203": "The record was changed by another job; it is shown again with its current values.",
	"NW19500": "The employee file could not be processed. Try again later.",
}
