// Package repositories implements the ports over Db2 for i through db2access.
package repositories

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw490r/domain"
	"milton_prism/core/services/nw490r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

// StoreDoer runs fn with the connected store (svcruntime.Holder[*db2access.Store]).
type StoreDoer interface {
	Do(fn func(*db2access.Store) error) error
}

// ProductTable declares PRDMST from the schema facts (DDS fields: NOT NULL WITH DEFAULT).
func ProductTable(schema string) (db2access.Table, error) {
	type colSpec struct{ name, typ, dft string }
	specs := []colSpec{
		{"PMPRD#", "DECIMAL(5, 0)", "ZEROS"},
		{"PMNAME", "CHAR(40)", "BLANKS"},
		{"PMSUP#", "DECIMAL(5, 0)", "ZEROS"},
		{"PMCATG", "NUMERIC(3, 0)", "ZEROS"},
		{"PMQPU", "CHAR(20)", "BLANKS"},
		{"PMPRIC", "DECIMAL(9, 2)", "ZEROS"},
		{"PMSTCK", "DECIMAL(5, 0)", "ZEROS"},
		{"PMONOR", "DECIMAL(5, 0)", "ZEROS"},
		{"PMROLV", "DECIMAL(5, 0)", "ZEROS"},
		{"PMDISC", "CHAR(1)", "BLANKS"},
	}
	cols := make([]db2access.Column, 0, len(specs))
	for _, sp := range specs {
		c, err := db2access.ColumnFromFacts(sp.name, sp.typ, "NOT_NULL", true, sp.dft)
		if err != nil {
			return db2access.Table{}, fmt.Errorf("nw490r: column %s: %w", sp.name, err)
		}
		cols = append(cols, c)
	}
	t, err := db2access.NewTable(schema, "PRDMST", cols...)
	if err != nil {
		return db2access.Table{}, fmt.Errorf("nw490r: table PRDMST: %w", err)
	}
	t, err = t.WithUniqueKey([]string{"PMPRD#"})
	if err != nil {
		return db2access.Table{}, fmt.Errorf("nw490r: PRDMST unique key: %w", err)
	}
	return t, nil
}

// Db2ProductRepository reads PRDMST in PRDMSTL1 order.
type Db2ProductRepository struct {
	store StoreDoer
	table db2access.Table
}

var _ ports.ProductRepository = (*Db2ProductRepository)(nil)

// NewDb2ProductRepository builds the repository.
func NewDb2ProductRepository(store StoreDoer, table db2access.Table) *Db2ProductRepository {
	return &Db2ProductRepository{store: store, table: table}
}

// ReadFrom is SETLL PRDMSTR with POSKEY then READ PRDMSTR until end of file or limit.
//
// PORT-NOTE: [PRDMSTL1 is read as its physical file ordered by name then arrival] The
// logical file has only the key PMNAME (no SELECT/OMIT, no LIFO or FCFO), so its order
// is PMNAME and, among equal names, the physical record order, which is what
// ORDER BY PMNAME, RRN gives on the table. Db2 orders the names in EBCDIC (*HEX) itself.
// The tie order was not verified against a replay.
func (r *Db2ProductRepository) ReadFrom(ctx context.Context, pos string, limit int) ([]domain.ProductRow, error) {
	ctx, span := otel.Tracer("nw490r").Start(ctx, "db2.PRDMST.read")
	defer span.End()
	var rows []db2access.Row
	err := r.store.Do(func(s *db2access.Store) error {
		var qerr error
		rows, qerr = s.Query(ctx, db2access.Select{
			Table:   r.table,
			Columns: []string{"PMPRD#", "PMNAME"},
			// POSKEY is 40 characters: W1POS moved left, blank padded.
			Where:   []db2access.Cond{{Column: "PMNAME", Op: db2access.Ge, Value: pos}},
			OrderBy: []db2access.Order{{Column: "PMNAME"}, db2access.ByArrival},
			Limit:   limit,
		})
		return qerr
	})
	if err != nil {
		span.SetStatus(codes.Error, "read failed")
		return nil, mapStoreError(err)
	}
	out := make([]domain.ProductRow, 0, len(rows))
	for _, row := range rows {
		num, err := row.Exact("PMPRD#")
		if err != nil {
			return nil, domainerr.Wrap(domainerr.Internal, "product number unreadable", err)
		}
		if !num.HasDec {
			return nil, domainerr.New(domainerr.Internal, "product number unreadable")
		}
		name, err := row.Text("PMNAME")
		if err != nil {
			return nil, domainerr.Wrap(domainerr.Internal, "product name unreadable", err)
		}
		out = append(out, domain.ProductRow{Number: num.Dec, Name: name})
	}
	return out, nil
}

func mapStoreError(err error) error {
	var dbErr *db2access.Error
	switch {
	case errors.Is(err, svcruntime.ErrNotReady):
		return domainerr.Wrap(domainerr.Unavailable, "product file unavailable", err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("nw490r: product read: %w", err)
	case errors.Is(err, db2access.ErrLimitTooLarge), errors.Is(err, db2access.ErrResultTooLarge), errors.Is(err, db2access.ErrResultMemoryBusy):
		return domainerr.Wrap(domainerr.ResourceExhausted, domain.CodeListUnavailable+": product list too large for the database settings", err)
	case errors.As(err, &dbErr):
		if dbErr.SQLState == db2access.SQLStateNotRepresentable {
			return domainerr.Wrap(domainerr.InvalidArgument, domain.CodeKeyInvalid+": starting name has a character the database cannot represent", err)
		}
		if dbErr.Retryable() {
			return domainerr.Wrap(domainerr.Unavailable, "product file unavailable", err)
		}
		return domainerr.Wrap(domainerr.Internal, "product read failed", err)
	}
	return domainerr.Wrap(domainerr.Internal, "product read failed", err)
}

// Ping is a cheap read that proves the store answers (readiness).
func (r *Db2ProductRepository) Ping(ctx context.Context) error {
	ctx, span := otel.Tracer("nw490r").Start(ctx, "db2.PRDMST.ping")
	defer span.End()
	err := r.store.Do(func(s *db2access.Store) error {
		_, qerr := s.Query(ctx, db2access.Select{Table: r.table, Columns: []string{"PMPRD#"},
			OrderBy: []db2access.Order{{Column: "PMPRD#"}}, Limit: 1})
		return qerr
	})
	if err != nil {
		span.SetStatus(codes.Error, "ping failed")
		return fmt.Errorf("nw490r: product file ping: %w", err)
	}
	return nil
}
