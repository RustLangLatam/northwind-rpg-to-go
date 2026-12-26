package grpc_handlers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	applog "milton_prism/pkg/log"
)

// RequestContextInterceptor attaches the request id (x-request-id or the trace id of
// traceparent, else generated) and the trace id to every log line of the call, and
// opens a span around the handler.
func RequestContextInterceptor() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		ctx, span := otel.Tracer("nw490r").Start(ctx, info.FullMethod)
		defer span.End()
		traceID := ""
		if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
			traceID = sc.TraceID().String()
		}
		md, _ := metadata.FromIncomingContext(ctx)
		id := first(md, "x-request-id")
		if id == "" {
			// traceparent: version-traceid-spanid-flags
			if parts := strings.Split(first(md, "traceparent"), "-"); len(parts) == 4 {
				id = parts[1]
			}
		}
		if id == "" {
			id = newID()
		}
		applog.SetRequestContext(id, traceID)
		defer applog.ClearRequestContext()
		return next(ctx, req)
	}
}

func first(md metadata.MD, key string) string {
	if v := md.Get(key); len(v) > 0 {
		return v[0]
	}
	return ""
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(b[:])
}
