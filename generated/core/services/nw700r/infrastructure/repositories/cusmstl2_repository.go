// Package repositories reads CUSMST through milton_prism/pkg/db2access.
package repositories

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw700r/domain"
	"milton_prism/core/services/nw700r/ports"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

var _ ports.CustomerRepository = (*CustomerRepository)(nil)
var _ ports.TextCollator = (*Collator)(nil)

// Column facts of CUSMST (DDS qddssrc/cusmst.pf): every field is NOT NULL WITH DEFAULT.
var cusmstColumns = []struct{ name, typ, def string }{
	{"CMCUST", "CHAR(5)", "BLANKS"}, {"CMNAME", "CHAR(40)", "BLANKS"}, {"CMCONT", "CHAR(30)", "BLANKS"},
	{"CMTITL", "CHAR(30)", "BLANKS"}, {"CMADDR", "CHAR(60)", "BLANKS"}, {"CMCITY", "CHAR(15)", "BLANKS"},
	{"CMREGN", "CHAR(15)", "BLANKS"}, {"CMPOST", "CHAR(10)", "BLANKS"}, {"CMCNTY", "CHAR(15)", "BLANKS"},
	{"CMPHON", "CHAR(24)", "BLANKS"}, {"CMFAX", "CHAR(24)", "BLANKS"}, {"CMSTAT", "CHAR(1)", "BLANKS"},
	{"CMCRDT", "NUMERIC(6, 0)", "ZEROS"}, {"CMCHDT", "NUMERIC(6, 0)", "ZEROS"}, {"CMCHUS", "CHAR(10)", "BLANKS"},
}

// CusmstTable declares CUSMST in schema (the DB2_LIBRARY of the connection). The unique
// key is CMCUST (DDS K with UNIQUE).
func CusmstTable(schema string) (db2access.Table, error) {
	cols := make([]db2access.Column, 0, len(cusmstColumns))
	for _, c := range cusmstColumns {
		col, err := db2access.ColumnFromFacts(c.name, c.typ, "NOT_NULL", true, c.def)
		if err != nil {
			return db2access.Table{}, err
		}
		cols = append(cols, col)
	}
	t, err := db2access.NewTable(schema, "CUSMST", cols...)
	if err != nil {
		return db2access.Table{}, err
	}
	return t.WithUniqueKey([]string{"CMCUST"})
}

// CustomerRepository reads the customers in the key order of CUSMSTL2.
type CustomerRepository struct {
	store *svcruntime.Holder[*db2access.Store]
	table db2access.Table
}

// NewCustomerRepository returns a repository over the store held by holder.
func NewCustomerRepository(holder *svcruntime.Holder[*db2access.Store], table db2access.Table) *CustomerRepository {
	return &CustomerRepository{store: holder, table: table}
}

// ListByCountryCityCustomer reads CUSMST ordered by CMCNTY, CMCITY, CMCUST: the keys of
// the logical file CUSMSTL2.
//
// PORT-NOTE: [The physical file CUSMST is read with the keys of CUSMSTL2] CUSMSTL2 has no select or omit and the same record format, so ORDER BY CMCNTY, CMCITY, CMCUST on the table returns the logical file's records in its key order; CMCUST is unique, so no two keys tie and no arrival order is needed. Db2 for i orders in EBCDIC (*HEX), as the logical file does.
//
// PORT-NOTE: [No Select.Limit: the read is capped by the store's row cap] The key range of CMCUST A(5) has no useful bound; a customer file larger than DB2_MAX_ROWS fails with ResourceExhausted instead of printing a truncated report.
func (r *CustomerRepository) ListByCountryCityCustomer(ctx context.Context) ([]domain.Customer, error) {
	ctx, span := otel.Tracer("nw700r").Start(ctx, "db2.query CUSMST")
	defer span.End()
	var rows []db2access.Row
	err := r.store.Do(func(s *db2access.Store) error {
		var qerr error
		rows, qerr = s.Query(ctx, db2access.Select{
			Table:   r.table,
			Columns: []string{"CMCUST", "CMNAME", "CMCITY", "CMCNTY", "CMSTAT"},
			OrderBy: []db2access.Order{{Column: "CMCNTY"}, {Column: "CMCITY"}, {Column: "CMCUST"}},
		})
		return qerr
	})
	if err != nil {
		span.SetStatus(codes.Error, "query failed")
		return nil, mapStoreError(err)
	}
	out := make([]domain.Customer, 0, len(rows))
	for _, row := range rows {
		var c domain.Customer
		for _, f := range []struct {
			name string
			dst  *string
		}{{"CMCUST", &c.Number}, {"CMNAME", &c.Name}, {"CMCITY", &c.City}, {"CMCNTY", &c.Country}, {"CMSTAT", &c.Status}} {
			v, err := row.Text(f.name)
			if err != nil {
				span.SetStatus(codes.Error, "read failed")
				return nil, fmt.Errorf("read column %s: %w", f.name, err)
			}
			*f.dst = v
		}
		out = append(out, c)
	}
	return out, nil
}

// mapStoreError classifies a store failure for the transport.
func mapStoreError(err error) error {
	var dbErr *db2access.Error
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, svcruntime.ErrNotReady):
		return domain.ErrStoreUnavailable(err)
	case errors.Is(err, db2access.ErrTooManyRows), errors.Is(err, db2access.ErrResultTooLarge), errors.Is(err, db2access.ErrResultMemoryBusy):
		return domain.ErrRowCapReached(err)
	case errors.As(err, &dbErr) && dbErr.SQLState == db2access.SQLStateNotRepresentable:
		return domain.ErrTextNotInCCSID(err)
	case errors.As(err, &dbErr) && dbErr.Retryable():
		return domain.ErrStoreUnavailable(err)
	}
	return fmt.Errorf("read CUSMST: %w", err)
}

// Collator compares character fields under a CCSID's EBCDIC order.
type Collator struct{ ccsid int }

// NewCollator returns the collator for the CMCNTY column's CCSID, or the job CCSID
// (DB2_CCSID) when the column declares none.
func NewCollator(table db2access.Table, jobCCSID int) (*Collator, error) {
	for _, c := range table.Columns() {
		if c.Name() == "CMCNTY" {
			if c.CCSID() != 0 {
				return &Collator{ccsid: c.CCSID()}, nil
			}
			return &Collator{ccsid: jobCCSID}, nil
		}
	}
	return nil, errors.New("CMCNTY is not a column of the table")
}

// Compare is db2access.CompareText under the collator's CCSID.
func (c *Collator) Compare(a, b string) (int, error) {
	return db2access.CompareText(c.ccsid, a, b)
}

// Ping is the cheap read behind /readyz: one CMCUST of CUSMST.
func (r *CustomerRepository) Ping(ctx context.Context) error {
	ctx, span := otel.Tracer("nw700r").Start(ctx, "db2.ping CUSMST")
	defer span.End()
	err := r.store.Do(func(s *db2access.Store) error {
		_, qerr := s.Query(ctx, db2access.Select{
			Table: r.table, Columns: []string{"CMCUST"},
			OrderBy: []db2access.Order{{Column: "CMCUST"}}, Limit: 1,
		})
		return qerr
	})
	if err != nil {
		span.SetStatus(codes.Error, "ping failed")
		return mapStoreError(err)
	}
	return nil
}

// Ready is the readiness check: the store is connected and answers a read.
func (r *CustomerRepository) Ready(ctx context.Context) error {
	if err := r.store.Ready(ctx); err != nil {
		return err
	}
	return r.Ping(ctx)
}
