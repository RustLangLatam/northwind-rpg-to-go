// Package repositories holds the Db2 for i adapter of the CODTBL port.
package repositories

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw500r/domain"
	"milton_prism/core/services/nw500r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

var _ ports.CodeRepository = (*Db2CodeRepository)(nil)

// tableName is the existing physical file; the schema is the operator's DB2_LIBRARY.
const tableName = "CODTBL"

// NewTable declares CODTBL exactly as the schema facts give it (DDS fields: NOT NULL WITH DEFAULT blanks).
func NewTable(schema string) (db2access.Table, error) {
	defs := [][2]string{
		{"CTTYPE", "CHAR(3)"}, {"CTCODE", "CHAR(10)"}, {"CTDESC", "CHAR(60)"},
		{"CTALT1", "CHAR(30)"}, {"CTALT2", "CHAR(10)"},
	}
	cols := make([]db2access.Column, 0, len(defs))
	for _, d := range defs {
		c, err := db2access.ColumnFromFacts(d[0], d[1], "NOT_NULL", true, "BLANKS")
		if err != nil {
			return db2access.Table{}, fmt.Errorf("declare %s: %w", d[0], err)
		}
		cols = append(cols, c)
	}
	t, err := db2access.NewTable(schema, tableName, cols...)
	if err != nil {
		return db2access.Table{}, err
	}
	return t.WithUniqueKey([]string{"CTTYPE", "CTCODE"})
}

// Db2CodeRepository reads and writes CODTBL through db2access.
type Db2CodeRepository struct {
	store *svcruntime.Holder[*db2access.Store]
	mode  db2access.CommitMode
	table db2access.Table
}

// NewDb2CodeRepository builds the adapter over a store holder.
func NewDb2CodeRepository(store *svcruntime.Holder[*db2access.Store], mode db2access.CommitMode, table db2access.Table) *Db2CodeRepository {
	return &Db2CodeRepository{store: store, mode: mode, table: table}
}

func traced(ctx context.Context, name string) (context.Context, func(error)) {
	ctx, sp := otel.Tracer("nw500r/db2").Start(ctx, name)
	return ctx, func(err error) {
		if err != nil {
			sp.SetStatus(codes.Error, "failed")
		}
		sp.End()
	}
}

// mapErr classifies a store failure for the transport.
func mapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	var dbErr *db2access.Error
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: %w", op, err)
	case errors.Is(err, svcruntime.ErrNotReady):
		return domainerr.Wrap(domainerr.Unavailable, "the database is not connected", fmt.Errorf("%s: %w", op, err))
	case errors.Is(err, db2access.ErrTooManyRows), errors.Is(err, db2access.ErrResultTooLarge), errors.Is(err, db2access.ErrLimitTooLarge):
		return domainerr.Wrap(domainerr.ResourceExhausted, "the result is too large", fmt.Errorf("%s: %w", op, err))
	case errors.As(err, &dbErr):
		switch {
		case dbErr.SQLState == db2access.SQLStateNotRepresentable, dbErr.SQLState == db2access.SQLStateInvalidText,
			dbErr.SQLState == db2access.SQLStateUnverifiableText:
			return domainerr.Wrap(domainerr.InvalidArgument, "NW14102: Failure_Text_Not_Representable: a character of the input cannot be stored in the column's CCSID", fmt.Errorf("%s: %w", op, err))
		case dbErr.SQLState == "23505" || dbErr.SQLCode == -803:
			return domainerr.Wrap(domainerr.AlreadyExists, domain.MsgExists, fmt.Errorf("%s: %w", op, err))
		case dbErr.Retryable():
			return domainerr.Wrap(domainerr.Aborted, "the record is locked by another job; retry", fmt.Errorf("%s: %w", op, err))
		}
		return domainerr.Wrap(domainerr.Unavailable, "the database failed", fmt.Errorf("%s: %w", op, err))
	}
	return fmt.Errorf("%s: %w", op, err)
}

func (r *Db2CodeRepository) query(ctx context.Context, sel db2access.Select) ([]db2access.Row, error) {
	var rows []db2access.Row
	err := r.store.Do(func(s *db2access.Store) error {
		var qerr error
		rows, qerr = s.Query(ctx, sel)
		return qerr
	})
	return rows, err
}

func toCode(row db2access.Row) (domain.Code, error) {
	var c domain.Code
	var err error
	for _, f := range []struct {
		name string
		dst  *string
	}{{"CTTYPE", &c.Type}, {"CTCODE", &c.Code}, {"CTDESC", &c.Desc}, {"CTALT1", &c.Alt1}, {"CTALT2", &c.Alt2}} {
		if *f.dst, err = row.Text(f.name); err != nil {
			return domain.Code{}, fmt.Errorf("column %s: %w", f.name, err)
		}
	}
	return c, nil
}

func (r *Db2CodeRepository) keyWhere(typ, code string) []db2access.Cond {
	return []db2access.Cond{
		{Column: "CTTYPE", Op: db2access.Eq, Value: typ},
		{Column: "CTCODE", Op: db2access.Eq, Value: code},
	}
}

// ListByType is SETLL by CTTYPE and READE: the records of one type, in key order (Db2 orders
// in the host's EBCDIC sequence). The limit is the subfile's 200 rows.
func (r *Db2CodeRepository) ListByType(ctx context.Context, typ string, limit int) ([]domain.Code, error) {
	ctx, end := traced(ctx, "db2.CODTBL.list")
	rows, err := r.query(ctx, db2access.Select{
		Table:   r.table,
		Where:   []db2access.Cond{{Column: "CTTYPE", Op: db2access.Eq, Value: typ}},
		OrderBy: []db2access.Order{{Column: "CTCODE"}},
		Limit:   limit,
	})
	end(err)
	if err != nil {
		return nil, mapErr("list CODTBL", err)
	}
	out := make([]domain.Code, 0, len(rows))
	for _, row := range rows {
		c, err := toCode(row)
		if err != nil {
			return nil, mapErr("read CODTBL row", err)
		}
		out = append(out, c)
	}
	return out, nil
}

// Get is CHAIN by the full key.
func (r *Db2CodeRepository) Get(ctx context.Context, typ, code string) (domain.Code, bool, error) {
	ctx, end := traced(ctx, "db2.CODTBL.get")
	rows, err := r.query(ctx, db2access.Select{Table: r.table, Where: r.keyWhere(typ, code), Limit: 2})
	end(err)
	if err != nil {
		return domain.Code{}, false, mapErr("get CODTBL", err)
	}
	if len(rows) == 0 {
		return domain.Code{}, false, nil
	}
	c, err := toCode(rows[0])
	if err != nil {
		return domain.Code{}, false, mapErr("read CODTBL row", err)
	}
	return c, true, nil
}

// write runs one statement: through InTx under a commit mode above *NONE, through Exec under *NONE.
func (r *Db2CodeRepository) write(ctx context.Context, st db2access.Stmt) (int64, error) {
	var n int64
	err := r.store.Do(func(s *db2access.Store) error {
		if r.mode.Transactional() {
			return s.InTx(ctx, func(tx *db2access.Tx) error {
				var e error
				n, e = tx.Exec(ctx, st)
				return e
			})
		}
		var e error
		n, e = s.Exec(ctx, st)
		return e
	})
	return n, err
}

// Insert is WRITE of a new record (every column is set).
func (r *Db2CodeRepository) Insert(ctx context.Context, rec domain.Code) error {
	st, err := r.table.Insert([]db2access.Assign{
		{Column: "CTTYPE", Value: rec.Type}, {Column: "CTCODE", Value: rec.Code},
		{Column: "CTDESC", Value: rec.Desc}, {Column: "CTALT1", Value: rec.Alt1}, {Column: "CTALT2", Value: rec.Alt2},
	})
	if err != nil {
		return mapErr("build INSERT", err)
	}
	ctx, end := traced(ctx, "db2.CODTBL.insert")
	_, err = r.write(ctx, st)
	end(err)
	return mapErr("insert CODTBL", err)
}

// UpdateIfUnchanged is UPDATE with the key and every column value the screen showed in its WHERE.
func (r *Db2CodeRepository) UpdateIfUnchanged(ctx context.Context, orig domain.Code, desc, alt1, alt2 string) (int64, error) {
	where := append(r.keyWhere(orig.Type, orig.Code),
		db2access.Cond{Column: "CTDESC", Op: db2access.Eq, Value: orig.Desc},
		db2access.Cond{Column: "CTALT1", Op: db2access.Eq, Value: orig.Alt1},
		db2access.Cond{Column: "CTALT2", Op: db2access.Eq, Value: orig.Alt2})
	st, err := r.table.Update([]db2access.Assign{
		{Column: "CTDESC", Value: desc}, {Column: "CTALT1", Value: alt1}, {Column: "CTALT2", Value: alt2},
	}, where)
	if err != nil {
		return 0, mapErr("build UPDATE", err)
	}
	ctx, end := traced(ctx, "db2.CODTBL.update")
	n, err := r.write(ctx, st)
	end(err)
	return n, mapErr("update CODTBL", err)
}

// Delete is DELETE of the record with the key.
func (r *Db2CodeRepository) Delete(ctx context.Context, typ, code string) (int64, error) {
	st, err := r.table.Delete(r.keyWhere(typ, code))
	if err != nil {
		return 0, mapErr("build DELETE", err)
	}
	ctx, end := traced(ctx, "db2.CODTBL.delete")
	n, err := r.write(ctx, st)
	end(err)
	return n, mapErr("delete CODTBL", err)
}

// Ping is a one-row read of the table, for readiness.
func (r *Db2CodeRepository) Ping(ctx context.Context) error {
	_, err := r.query(ctx, db2access.Select{Table: r.table, Columns: []string{"CTTYPE"}, Limit: 1})
	return mapErr("ping CODTBL", err)
}
