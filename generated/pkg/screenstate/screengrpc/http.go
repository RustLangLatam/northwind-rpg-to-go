package screengrpc

import (
	"errors"
	"fmt"
	"net/http"

	spb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"

	"milton_prism/pkg/screenstate"
)

// An HTTP-protocol screen service answers a refusal with the body grpc-gateway writes for
// Refused on a gRPC one (ADR-0072 amendment 18): HTTP 400 and the google.rpc.Status as
// protojson, `{"code":3,"message":"Value entered for field is not valid.","details":
// [{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"DISPLAY_STATION_REFUSED",
// "domain":"screen.ibmi","metadata":{"field":...,"screen_state":...}}]}`. A client reads
// the same fields whichever transport the service has, and through the api-gateway too.

// maxErrorBody bounds what FromHTTP reads of an error body: a sealed state is at most
// screenstate.MaxEncodedLen, the rest of the status is small.
const maxErrorBody = screenstate.MaxEncodedLen + 4<<10

// WriteHTTP answers r on an HTTP screen service: sealed is the service's state with
// r.Device in it, sealed with screenstate.Seal.
func WriteHTTP(w http.ResponseWriter, r *screenstate.Refusal, sealed string) {
	st := status.Convert(Refused(r, sealed))
	body, err := protojson.Marshal(st.Proto())
	if err != nil { // a Status with an ErrorInfo always marshals
		http.Error(w, "screengrpc: refusal body: "+err.Error(), http.StatusInternalServerError)
		return
	}
	code := http.StatusBadRequest // grpc-gateway's HTTPStatusFromCode(InvalidArgument)
	if st.Code() != codes.InvalidArgument {
		code = http.StatusInternalServerError // Refused's own Internal fallback
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

// FromHTTP turns an HTTP error response of a screen service or the api-gateway (code
// 400 or more, body a google.rpc.Status) back into the gRPC status error it encodes, so
// StateOf and status.Code read a refusal the same way from both transports. A body that
// is not a Status is an error carrying the HTTP code; a code below 400 is nil.
func FromHTTP(code int, body []byte) error {
	if code < 400 {
		return nil
	}
	if len(body) > maxErrorBody {
		return fmt.Errorf("screengrpc: HTTP %d with an error body over %d bytes", code, maxErrorBody)
	}
	var st spb.Status
	if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(body, &st); err != nil || st.GetCode() == 0 {
		return errors.New("screengrpc: HTTP " + http.StatusText(code) + fmt.Sprintf(" (%d) without a google.rpc.Status body", code))
	}
	return status.FromProto(&st).Err()
}
