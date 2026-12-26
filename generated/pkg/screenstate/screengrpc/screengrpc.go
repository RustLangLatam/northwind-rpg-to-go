// Package screengrpc carries a display-station refusal over gRPC (ADR-0072 amendment
// 17): InvalidArgument with the display station's message, and a google.rpc.ErrorInfo
// detail whose metadata holds the refused field and the new sealed screen_state. The
// client sends that state on its next call, so a CA key after the refusal reaches the
// program with the refused input, as on the host. The service and the replay use the
// same functions, so the encoding has one definition. An HTTP-protocol service answers
// with WriteHTTP, the body grpc-gateway writes for the same error, and FromHTTP reads
// either body back into the error StateOf takes (http.go, ADR-0072 amendment 18).
package screengrpc

import (
	"errors"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"milton_prism/pkg/screenstate"
)

const (
	// Domain and Reason name the ErrorInfo detail of a refusal.
	Domain = "screen.ibmi"
	Reason = "DISPLAY_STATION_REFUSED"
	// FieldKey and StateKey are its metadata keys.
	FieldKey = "field"
	StateKey = "screen_state"
)

// Refused is the error a screen rpc returns for r: sealed is the service's state with
// r.Device in it, sealed with screenstate.Seal.
func Refused(r *screenstate.Refusal, sealed string) error {
	st, err := status.New(codes.InvalidArgument, screenstate.InvalidValueMessage).WithDetails(&errdetails.ErrorInfo{
		Domain:   Domain,
		Reason:   Reason,
		Metadata: map[string]string{FieldKey: r.Field, StateKey: sealed},
	})
	if err != nil { // only a detail that cannot be marshalled; ErrorInfo always can
		return status.Error(codes.Internal, "screengrpc: refusal detail: "+err.Error())
	}
	return st.Err()
}

// StateOf returns the refused field and the screen_state of a refusal error; ok is
// false for any other error.
func StateOf(err error) (field, state string, ok bool) {
	var se interface{ GRPCStatus() *status.Status }
	if err == nil || !errors.As(err, &se) {
		return "", "", false
	}
	st := se.GRPCStatus()
	if st.Code() != codes.InvalidArgument {
		return "", "", false
	}
	for _, d := range st.Details() {
		if ei, isInfo := d.(*errdetails.ErrorInfo); isInfo && ei.GetDomain() == Domain && ei.GetReason() == Reason {
			return ei.GetMetadata()[FieldKey], ei.GetMetadata()[StateKey], true
		}
	}
	return "", "", false
}
