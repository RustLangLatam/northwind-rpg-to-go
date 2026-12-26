package repositories

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"milton_prism/core/services/nw520r/domain"
	"milton_prism/core/services/nw520r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

// Db2 implements the three ports over one store held by a svcruntime.Holder.
type Db2 struct {
	holder *svcruntime.Holder[*db2access.Store]
	tables Tables
	mode   db2access.CommitMode
	tracer trace.Tracer
}

var (
	_ ports.CustomerReader   = (*Db2)(nil)
	_ ports.CodeTableReader  = (*Db2)(nil)
	_ ports.DemographicStore = (*Db2)(nil)
)

// NewDb2 builds the repository. mode is DB2_COMMIT_MODE: under any mode but *NONE every
// write runs in Store.InTx.
func NewDb2(holder *svcruntime.Holder[*db2access.Store], tables Tables, mode db2access.CommitMode) *Db2 {
	return &Db2{holder: holder, tables: tables, mode: mode, tracer: otel.Tracer("nw520r/db2")}
}

// Ping is the cheap readiness probe: one row of CUSMST's key.
func (r *Db2) Ping(ctx context.Context) error {
	if err := r.holder.Ready(ctx); err != nil {
		return err
	}
	return r.query(ctx, "ping", db2access.Select{Table: r.tables.Cusmst, Columns: []string{"CMCUST"}, Limit: 1}, func([]db2access.Row) error { return nil })
}

// query runs a read inside a span around the datastore call.
func (r *Db2) query(ctx context.Context, op string, sel db2access.Select, fn func([]db2access.Row) error) error {
	ctx, span := r.tracer.Start(ctx, "db2."+op, trace.WithAttributes(attribute.String("db.table", sel.Table.Name())))
	defer span.End()
	err := r.holder.Do(func(s *db2access.Store) error {
		rows, err := s.Query(ctx, sel)
		if err != nil {
			return err
		}
		return fn(rows)
	})
	if err != nil {
		span.SetStatus(codes.Error, "db2 call failed")
		return mapErr(err)
	}
	return nil
}

// write runs one built statement in a span; under commitment control it is a unit of work.
func (r *Db2) write(ctx context.Context, op string, st db2access.Stmt) (int64, error) {
	ctx, span := r.tracer.Start(ctx, "db2."+op)
	defer span.End()
	var n int64
	err := r.holder.Do(func(s *db2access.Store) error {
		if !r.mode.Transactional() {
			var err error
			n, err = s.Exec(ctx, st)
			return err
		}
		return s.InTx(ctx, func(tx *db2access.Tx) error {
			var err error
			n, err = tx.Exec(ctx, st)
			return err
		})
	})
	if err != nil {
		span.SetStatus(codes.Error, "db2 call failed")
		return 0, mapErr(err)
	}
	return n, nil
}

// Name is CHAIN CUSMSTR.
func (r *Db2) Name(ctx context.Context, customer string) (string, bool, error) {
	var name string
	var found bool
	err := r.query(ctx, "chain_cusmst", db2access.Select{Table: r.tables.Cusmst, Columns: []string{"CMNAME"},
		Where: []db2access.Cond{{Column: "CMCUST", Op: db2access.Eq, Value: customer}}, Limit: 1},
		func(rows []db2access.Row) error {
			if len(rows) == 0 {
				return nil
			}
			v, err := rows[0].Text("CMNAME")
			if err != nil {
				return err
			}
			name, found = v, true
			return nil
		})
	return name, found, err
}

// Description is CHAIN CODTBLR.
func (r *Db2) Description(ctx context.Context, tableType, code string) (string, bool, error) {
	var desc string
	var found bool
	err := r.query(ctx, "chain_codtbl", db2access.Select{Table: r.tables.Codtbl, Columns: []string{"CTDESC"},
		Where: []db2access.Cond{
			{Column: "CTTYPE", Op: db2access.Eq, Value: tableType},
			{Column: "CTCODE", Op: db2access.Eq, Value: code}}, Limit: 1},
		func(rows []db2access.Row) error {
			if len(rows) == 0 {
				return nil
			}
			v, err := rows[0].Text("CTDESC")
			if err != nil {
				return err
			}
			desc, found = v, true
			return nil
		})
	return desc, found, err
}

// List is SETLL plus READE on CUSDEM. The ORDER BY of Db2 for i runs in the *HEX
// sequence, which is the EBCDIC order of the key, so no re-sort is needed; CDTYPE is
// unique within a customer, so there are no ties to keep in arrival order.
func (r *Db2) List(ctx context.Context, customer string, limit int) ([]string, error) {
	var out []string
	err := r.query(ctx, "list_cusdem", db2access.Select{Table: r.tables.Cusdem, Columns: []string{"CDTYPE"},
		Where:   []db2access.Cond{{Column: "CDCUST", Op: db2access.Eq, Value: customer}},
		OrderBy: []db2access.Order{{Column: "CDTYPE"}}, Limit: limit},
		func(rows []db2access.Row) error {
			for _, row := range rows {
				v, err := row.Text("CDTYPE")
				if err != nil {
					return err
				}
				out = append(out, v)
			}
			return nil
		})
	return out, err
}

func (r *Db2) keyWhere(customer, typ string) []db2access.Cond {
	return []db2access.Cond{
		{Column: "CDCUST", Op: db2access.Eq, Value: customer},
		{Column: "CDTYPE", Op: db2access.Eq, Value: typ}}
}

// Exists is CHAIN CUSDEMR.
func (r *Db2) Exists(ctx context.Context, customer, typ string) (bool, error) {
	found := false
	err := r.query(ctx, "chain_cusdem", db2access.Select{Table: r.tables.Cusdem, Columns: []string{"CDCUST"},
		Where: r.keyWhere(customer, typ), Limit: 1},
		func(rows []db2access.Row) error { found = len(rows) > 0; return nil })
	return found, err
}

// Add is WRITE CUSDEMR.
func (r *Db2) Add(ctx context.Context, customer, typ string) error {
	st, err := r.tables.Cusdem.Insert([]db2access.Assign{
		{Column: "CDCUST", Value: customer}, {Column: "CDTYPE", Value: typ}})
	if err != nil {
		return domainerr.Wrap(domainerr.InvalidArgument, domain.MsgInvalidField, err)
	}
	_, err = r.write(ctx, "write_cusdem", st)
	return err
}

// Remove is DELETE CUSDEMR.
func (r *Db2) Remove(ctx context.Context, customer, typ string) (bool, error) {
	st, err := r.tables.Cusdem.Delete(r.keyWhere(customer, typ))
	if err != nil {
		return false, domainerr.Wrap(domainerr.InvalidArgument, domain.MsgInvalidField, err)
	}
	n, err := r.write(ctx, "delete_cusdem", st)
	return n > 0, err
}

// mapErr classifies a store failure for the transport.
func mapErr(err error) error {
	var dbErr *db2access.Error
	switch {
	case errors.Is(err, svcruntime.ErrNotReady):
		return domain.ErrStoreDown(err)
	case errors.As(err, &dbErr):
		switch {
		case dbErr.SQLState == "23505":
			return domain.ErrAlreadyExists(err)
		case dbErr.SQLState == db2access.SQLStateNotRepresentable:
			return domainerr.Wrap(domainerr.InvalidArgument, domain.MsgInvalidField, err)
		case dbErr.Retryable() || dbErr.Unknown:
			return domain.ErrStoreDown(err)
		}
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return err
	}
	return domain.ErrStoreDown(err)
}
