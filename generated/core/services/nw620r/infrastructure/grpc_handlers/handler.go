// Package grpchandlers exposes the invoice use case over gRPC.
package grpchandlers

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw620r/application"
	"milton_prism/core/shared/svcruntime"
	nw620rv1 "milton_prism/pkg/pb/gen/milton_prism/services/nw620r/v1"
)

// Handler is the Nw620rService server.
type Handler struct {
	nw620rv1.UnimplementedNw620RServiceServer
	svc      *application.Service
	invoices *prometheus.CounterVec // labelled by status
}

// NewHandler builds the handler.
func NewHandler(svc *application.Service, invoices *prometheus.CounterVec) *Handler {
	return &Handler{svc: svc, invoices: invoices}
}

// Nw620R prints the invoice of the order in PORD.
func (h *Handler) Nw620R(ctx context.Context, req *nw620rv1.Nw620RRequest) (*nw620rv1.Nw620RResponse, error) {
	ctx, span := otel.Tracer("nw620r/handler").Start(ctx, "Nw620r")
	defer span.End()
	res, err := h.svc.PrintInvoice(ctx, req.GetPord())
	if err != nil {
		span.SetStatus(codes.Error, "PrintInvoice failed")
		return nil, svcruntime.StatusError(err)
	}
	h.invoices.WithLabelValues(res.Status).Inc()
	return &nw620rv1.Nw620RResponse{Status: res.Status, Pord: res.Order}, nil
}
