// Package repositories adapts the ports to Db2 for i through db2access.
package repositories

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw190r/domain"
	"milton_prism/core/services/nw190r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

var _ ports.CustomerRepository = (*Db2CustomerRepository)(nil)

// NewCustomerTable declares CUSMST exactly as the schema facts give it. The library is
// the connection's default schema (DB2_LIBRARY), so the schema name here is the one the
// operator's library carries; it is passed in by the composition root.
func NewCustomerTable(schema string) (db2access.Table, error) {
	// DDS fields without ALWNULL are NOT NULL WITH DEFAULT (blanks / zeros).
	col := func(name, typ, dft string) (db2access.Column, error) {
		return db2access.ColumnFromFacts(name, typ, "NOT_NULL", true, dft)
	}
	spec := []struct{ name, typ, dft string }{
		{"CMCUST", "CHAR(5)", "BLANKS"}, {"CMNAME", "CHAR(40)", "BLANKS"},
		{"CMCONT", "CHAR(30)", "BLANKS"}, {"CMTITL", "CHAR(30)", "BLANKS"},
		{"CMADDR", "CHAR(60)", "BLANKS"}, {"CMCITY", "CHAR(15)", "BLANKS"},
		{"CMREGN", "CHAR(15)", "BLANKS"}, {"CMPOST", "CHAR(10)", "BLANKS"},
		{"CMCNTY", "CHAR(15)", "BLANKS"}, {"CMPHON", "CHAR(24)", "BLANKS"},
		{"CMFAX", "CHAR(24)", "BLANKS"}, {"CMSTAT", "CHAR(1)", "BLANKS"},
		{"CMCRDT", "NUMERIC(6, 0)", "ZEROS"}, {"CMCHDT", "NUMERIC(6, 0)", "ZEROS"},
		{"CMCHUS", "CHAR(10)", "BLANKS"},
	}
	cols := make([]db2access.Column, 0, len(spec))
	for _, s := range spec {
		c, err := col(s.name, s.typ, s.dft)
		if err != nil {
			return db2access.Table{}, fmt.Errorf("customer table: %w", err)
		}
		cols = append(cols, c)
	}
	t, err := db2access.NewTable(schema, "CUSMST", cols...)
	if err != nil {
		return db2access.Table{}, fmt.Errorf("customer table: %w", err)
	}
	return t.WithUniqueKey([]string{"CMCUST"})
}

// Db2CustomerRepository reads CUSMST in the key order of the logical file CUSMSTL1.
type Db2CustomerRepository struct {
	store *svcruntime.Holder[*db2access.Store]
	table db2access.Table
}

// NewDb2CustomerRepository wraps the store holder.
func NewDb2CustomerRepository(store *svcruntime.Holder[*db2access.Store], table db2access.Table) *Db2CustomerRepository {
	return &Db2CustomerRepository{store: store, table: table}
}

// ListFrom is SETLL POSKEY CUSMSTR and READ CUSMSTR up to limit records.
//
// PORT-NOTE: [CUSMSTL1 is read as CUSMST ordered by CMNAME and arrival] The logical file
// has no select/omit and its only key is CMNAME (no LIFO/FCFO), so a read of the physical
// file with CMNAME >= POSKEY ORDER BY CMNAME, RRN gives the same records in the same order;
// the logical file's own record number is not available through db2access. Db2 orders by
// the *HEX sequence, which is the EBCDIC order of the key, so no re-sort happens in Go.
// Status D (deleted) customers stay in the list: the program never tests CMSTAT.
func (r *Db2CustomerRepository) ListFrom(ctx context.Context, pos string, limit int) ([]domain.Customer, error) {
	poskey, err := posKey(pos)
	if err != nil {
		return nil, err
	}
	sel := db2access.Select{
		Table:   r.table,
		Columns: []string{"CMCUST", "CMNAME"},
		Where:   []db2access.Cond{{Column: "CMNAME", Op: db2access.Ge, Value: poskey}},
		OrderBy: []db2access.Order{{Column: "CMNAME"}, db2access.ByArrival},
		Limit:   limit,
	}
	rows, err := r.query(ctx, "customer.list_from", sel)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Customer, 0, len(rows))
	for _, row := range rows {
		cust, err := row.Text("CMCUST")
		if err != nil {
			return nil, mapErr(err)
		}
		name, err := row.Text("CMNAME")
		if err != nil {
			return nil, mapErr(err)
		}
		out = append(out, toCustomer(cust, name))
	}
	return out, nil
}

// toCustomer is MOVEL CMCUST W1KEY and MOVEL CMNAME W1NAME (40 into 36 characters).
func toCustomer(cmcust, cmname string) domain.Customer {
	return domain.Customer{
		Key:  domain.Fit(domain.KeyLen, domain.Fit(domain.KeyLen, cmcust)),
		Name: domain.Fit(domain.NameLen, domain.Fit(domain.PosKeyLen, cmname)),
	}
}

// posKey is MOVE *BLANKS POSKEY followed by MOVEL W1POS POSKEY.
func posKey(pos string) (string, error) {
	if err := domain.CheckLen("W1POS", pos, domain.PosLen); err != nil {
		return "", err
	}
	return domain.Fit(domain.PosKeyLen, domain.Fit(domain.PosLen, pos)), nil
}

// Ping reads one key; it proves the connection and the table answer.
func (r *Db2CustomerRepository) Ping(ctx context.Context) error {
	_, err := r.query(ctx, "customer.ping", db2access.Select{
		Table: r.table, Columns: []string{"CMCUST"}, Limit: 1,
		OrderBy: []db2access.Order{{Column: "CMCUST"}},
	})
	return err
}

func (r *Db2CustomerRepository) query(ctx context.Context, span string, sel db2access.Select) ([]db2access.Row, error) {
	ctx, sp := otel.Tracer("nw190r").Start(ctx, "db2 "+span)
	defer sp.End()
	var rows []db2access.Row
	err := r.store.Do(func(s *db2access.Store) error {
		var qerr error
		rows, qerr = s.Query(ctx, sel)
		return qerr
	})
	if err != nil {
		sp.SetStatus(codes.Error, "query failed")
		return nil, mapErr(err)
	}
	return rows, nil
}

// mapErr classifies a store failure for the transport. The cause stays in the chain.
func mapErr(err error) error {
	var dbErr *db2access.Error
	switch {
	case errors.Is(err, svcruntime.ErrNotReady):
		return domainerr.Wrap(domainerr.Unavailable, "customer store is not available", err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("customer store call ended: %w", err)
	case errors.As(err, &dbErr):
		switch dbErr.SQLState {
		case db2access.SQLStateNotRepresentable, db2access.SQLStateUnverifiableText, db2access.SQLStateInvalidText:
			return domainerr.Wrap(domainerr.InvalidArgument, "W1POS holds a character the job CCSID cannot represent", err)
		}
		if dbErr.Retryable() || dbErr.Op == "connect" || dbErr.Op == "open" || strings.HasPrefix(dbErr.SQLState, "08") {
			return domainerr.Wrap(domainerr.Unavailable, "customer store is not available", err)
		}
	case errors.Is(err, db2access.ErrResultMemoryBusy):
		return domainerr.Wrap(domainerr.Unavailable, "customer store is busy", err)
	}
	return domainerr.Wrap(domainerr.Internal, "customer store failed", err)
}
