// Package grpc_handlers maps the wire messages of Nw700rService to the application.
package grpc_handlers

import (
	"context"
	"strconv"
	"sync/atomic"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/metadata"

	"milton_prism/core/services/nw700r/application"
	"milton_prism/core/shared/svcruntime"
	applog "milton_prism/pkg/log"
	nw700rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw700r/v1"
)

var _ nw700rv1.Nw700RServiceServer = (*Handler)(nil)

// Handler implements Nw700rServiceServer.
type Handler struct {
	nw700rv1.UnimplementedNw700RServiceServer
	svc  *application.Service
	runs *prometheus.CounterVec
}

// NewHandler registers the service's counter on reg and returns the handler.
func NewHandler(svc *application.Service, reg prometheus.Registerer) (*Handler, error) {
	runs := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "nw700r_runs_total", Help: "Customer list runs by outcome.",
	}, []string{"outcome"})
	if err := reg.Register(runs); err != nil {
		return nil, err
	}
	return &Handler{svc: svc, runs: runs}, nil
}

// Nw700R runs the customer list by country (NW700R, submitted by NW700C).
func (h *Handler) Nw700R(ctx context.Context, _ *nw700rv1.Nw700RRequest) (*nw700rv1.Nw700RResponse, error) {
	ctx, span := otel.Tracer("nw700r").Start(ctx, "Nw700rService/Nw700r")
	defer span.End()
	applog.SetRequestContext(requestID(ctx), span.SpanContext().TraceID().String())
	defer applog.ClearRequestContext()

	sum, err := h.svc.Run(ctx)
	if err != nil {
		span.SetStatus(codes.Error, "run failed")
		h.runs.WithLabelValues("error").Inc()
		return nil, svcruntime.StatusError(err)
	}
	h.runs.WithLabelValues("ok").Inc()
	return &nw700rv1.Nw700RResponse{
		Status: "COMPLETED customers=" + strconv.Itoa(sum.Customers) + " lines=" + strconv.Itoa(sum.Lines),
	}, nil
}

// requestSeq numbers the calls that arrive with neither a request id nor a trace id.
var requestSeq atomic.Uint64

// requestID is x-request-id, else the trace id of an incoming traceparent, else a new id.
func requestID(ctx context.Context) string {
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if v := md.Get("x-request-id"); len(v) > 0 && v[0] != "" {
			return v[0]
		}
	}
	if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
		return sc.TraceID().String()
	}
	return "nw700r-" + strconv.FormatUint(requestSeq.Add(1), 10)
}
