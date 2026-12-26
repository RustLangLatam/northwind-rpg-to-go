package grpchandlers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	applog "milton_prism/pkg/log"
)

// RequestContext attaches the correlation id (x-request-id, else the trace id of
// traceparent, else a generated one) and the trace id to every log line of the call.
func RequestContext(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	id := ""
	traceID := trace.SpanContextFromContext(ctx).TraceID().String()
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if v := md.Get("x-request-id"); len(v) > 0 {
			id = v[0]
		}
		if tp := md.Get("traceparent"); len(tp) > 0 {
			if parts := strings.Split(tp[0], "-"); len(parts) == 4 && !trace.SpanContextFromContext(ctx).IsValid() {
				traceID = parts[1]
			}
		}
	}
	if !safeID(id) {
		id = ""
	}
	if id == "" {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err == nil {
			id = hex.EncodeToString(b)
		}
	}
	applog.SetRequestContext(id, traceID)
	defer applog.ClearRequestContext()
	return next(ctx, req)
}

// safeID accepts the characters of a correlation id only, so a header cannot forge a log line.
func safeID(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		ok := c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !ok {
			return false
		}
	}
	return true
}
