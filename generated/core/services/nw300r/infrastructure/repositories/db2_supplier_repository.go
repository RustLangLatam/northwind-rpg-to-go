// Package repositories holds the Db2 for i adapter of the supplier port.
package repositories

import (
	"context"
	"errors"
	"fmt"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"milton_prism/core/services/nw300r/domain"
	"milton_prism/core/services/nw300r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

var _ ports.SupplierRepository = (*Db2SupplierRepository)(nil)

// Schema and table of the existing physical file SUPMST (DDS qddssrc/supmst.pf).
const (
	supmstTable = "SUPMST"
	colSup      = "SMSUP#"
)

// supplierColumns lists every column of SUPMSTR with the type the facts give. A DDS
// field without ALWNULL and DFT is NOT NULL WITH DEFAULT (zeros or blanks).
var supplierColumns = []struct{ name, typ, dft string }{
	{"SMSUP#", "DECIMAL(5, 0)", "ZEROS"},
	{"SMNAME", "CHAR(40)", "BLANKS"},
	{"SMCONT", "CHAR(30)", "BLANKS"},
	{"SMTITL", "CHAR(30)", "BLANKS"},
	{"SMADDR", "CHAR(60)", "BLANKS"},
	{"SMCITY", "CHAR(15)", "BLANKS"},
	{"SMREGN", "CHAR(15)", "BLANKS"},
	{"SMPOST", "CHAR(10)", "BLANKS"},
	{"SMCNTY", "CHAR(15)", "BLANKS"},
	{"SMPHON", "CHAR(24)", "BLANKS"},
	{"SMFAX", "CHAR(24)", "BLANKS"},
	{"SMHOME", "CHAR(80)", "BLANKS"},
	{"SMSTAT", "CHAR(1)", "BLANKS"},
}

// SupplierTable builds the db2access table of SUPMST in schema (the library of the file).
// Its unique key is SMSUP# (DDS UNIQUE with K SMSUP#).
func SupplierTable(schema string) (db2access.Table, error) {
	cols := make([]db2access.Column, 0, len(supplierColumns))
	for _, c := range supplierColumns {
		col, err := db2access.ColumnFromFacts(c.name, c.typ, "NOT_NULL", true, c.dft)
		if err != nil {
			return db2access.Table{}, err
		}
		cols = append(cols, col)
	}
	t, err := db2access.NewTable(schema, supmstTable, cols...)
	if err != nil {
		return db2access.Table{}, err
	}
	return t.WithUniqueKey([]string{colSup})
}

// Db2SupplierRepository reads and writes SUPMST through db2access only.
type Db2SupplierRepository struct {
	holder *svcruntime.Holder[*db2access.Store]
	table  db2access.Table
	mode   db2access.CommitMode
}

// NewDb2SupplierRepository wraps the store holder; mode is DB2_COMMIT_MODE.
func NewDb2SupplierRepository(h *svcruntime.Holder[*db2access.Store], table db2access.Table, mode db2access.CommitMode) *Db2SupplierRepository {
	return &Db2SupplierRepository{holder: h, table: table, mode: mode}
}

func span(ctx context.Context, name string) (context.Context, func(error)) {
	ctx, sp := otel.Tracer("nw300r").Start(ctx, "db2."+name, trace.WithSpanKind(trace.SpanKindClient))
	return ctx, func(err error) {
		if err != nil {
			sp.SetStatus(codes.Error, "failed")
		}
		sp.End()
	}
}

// mapErr turns a db2access failure into the domain's kinds; the cause is kept with %w.
func mapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, svcruntime.ErrNotReady) {
		return domainerr.Wrap(domainerr.Unavailable, "database not connected", err)
	}
	var dbe *db2access.Error
	if errors.As(err, &dbe) {
		switch {
		case dbe.SQLState == db2access.SQLStateNotRepresentable || dbe.SQLState == db2access.SQLStateUnverifiableText || dbe.SQLState == db2access.SQLStateInvalidText:
			return domainerr.Wrap(domainerr.InvalidArgument, domain.CodeNotRepresentable+": a character cannot be stored in the database code page", err)
		case dbe.SQLState == "23505" || dbe.SQLCode == -803:
			return domain.ErrSupplierExists(err)
		case dbe.Retryable():
			return domainerr.Wrap(domainerr.Aborted, "record in use by another user", err)
		case strings.HasPrefix(dbe.SQLState, "08"):
			return domainerr.Wrap(domainerr.Unavailable, "database unavailable", err)
		}
	}
	return fmt.Errorf("nw300r: %s: %w", op, err)
}

func (r *Db2SupplierRepository) query(ctx context.Context, op string, sel db2access.Select) ([]db2access.Row, error) {
	ctx, end := span(ctx, op)
	var rows []db2access.Row
	err := r.holder.Do(func(s *db2access.Store) error {
		var qerr error
		rows, qerr = s.Query(ctx, sel)
		return qerr
	})
	end(err)
	return rows, mapErr(op, err)
}

// write runs one statement: through a unit of work under commitment control, directly
// under *NONE.
func (r *Db2SupplierRepository) write(ctx context.Context, op string, st db2access.Stmt) (int64, error) {
	ctx, end := span(ctx, op)
	var n int64
	err := r.holder.Do(func(s *db2access.Store) error {
		if r.mode.Transactional() {
			return s.InTx(ctx, func(tx *db2access.Tx) error {
				var xerr error
				n, xerr = tx.Exec(ctx, st)
				return xerr
			})
		}
		var xerr error
		n, xerr = s.Exec(ctx, st)
		return xerr
	})
	end(err)
	return n, mapErr(op, err)
}

// ListByName implements ports.SupplierRepository.
func (r *Db2SupplierRepository) ListByName(ctx context.Context, pos string, limit int) ([]domain.ListEntry, error) {
	sel := db2access.Select{
		Table:   r.table,
		Columns: []string{colSup, "SMNAME", "SMCITY", "SMCNTY"},
		// PORT-GAP: [Logical file SUPMSTL1 is read as SUPMST ordered by name] The tie order of equal names is the arrival order of the physical file; the DDS of SUPMSTL1 declares no FIFO, LIFO or FCFO, so the host's own order of duplicate names is not reproduced.
		OrderBy: []db2access.Order{{Column: "SMNAME"}, db2access.ByArrival},
		Limit:   limit,
	}
	if !domain.IsBlank(pos) { // SETLL with a blank key starts at the first record
		sel.Where = []db2access.Cond{{Column: "SMNAME", Op: db2access.Ge, Value: pos}}
	}
	rows, err := r.query(ctx, "list", sel)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ListEntry, 0, len(rows))
	for _, row := range rows {
		sup, err := supOf(row)
		if err != nil {
			return nil, err
		}
		e := domain.ListEntry{Sup: sup}
		for col, dst := range map[string]*string{"SMNAME": &e.Name, "SMCITY": &e.City, "SMCNTY": &e.Cnty} {
			if *dst, err = row.Text(col); err != nil {
				return nil, mapErr("list", err)
			}
			*dst = strings.TrimRight(*dst, " ")
		}
		out = append(out, e)
	}
	return out, nil
}

func supOf(row db2access.Row) (cobolnum.Dec, error) {
	ex, err := row.Exact(colSup)
	if err != nil {
		return cobolnum.Dec{}, mapErr("read", err)
	}
	if !ex.HasDec {
		return cobolnum.Dec{}, errors.New("nw300r: SMSUP# has no decimal value")
	}
	return ex.Dec, nil
}

// Get implements ports.SupplierRepository.
func (r *Db2SupplierRepository) Get(ctx context.Context, sup cobolnum.Dec) (domain.Supplier, bool, error) {
	rows, err := r.query(ctx, "chain", db2access.Select{
		Table: r.table,
		Where: []db2access.Cond{{Column: colSup, Op: db2access.Eq, Value: sup.Plain()}},
		Limit: 1,
	})
	if err != nil || len(rows) == 0 {
		return domain.Supplier{}, false, err
	}
	rec, err := recordOf(rows[0])
	return rec, err == nil, err
}

func recordOf(row db2access.Row) (domain.Supplier, error) {
	sup, err := supOf(row)
	if err != nil {
		return domain.Supplier{}, err
	}
	rec := domain.Supplier{Sup: sup}
	for col, dst := range textFields(&rec) {
		v, err := row.Text(col)
		if err != nil {
			return domain.Supplier{}, mapErr("read", err)
		}
		*dst = strings.TrimRight(v, " ")
	}
	return rec, nil
}

func textFields(s *domain.Supplier) map[string]*string {
	return map[string]*string{
		"SMNAME": &s.Name, "SMCONT": &s.Cont, "SMTITL": &s.Titl, "SMADDR": &s.Addr,
		"SMCITY": &s.City, "SMREGN": &s.Regn, "SMPOST": &s.Post, "SMCNTY": &s.Cnty,
		"SMPHON": &s.Phon, "SMFAX": &s.Fax, "SMHOME": &s.Home, "SMSTAT": &s.Stat,
	}
}

// nonKey is the order in which the non-key columns are written.
var nonKey = []string{"SMNAME", "SMCONT", "SMTITL", "SMADDR", "SMCITY", "SMREGN", "SMPOST", "SMCNTY", "SMPHON", "SMFAX", "SMHOME", "SMSTAT"}

func assigns(s domain.Supplier) []db2access.Assign {
	f := textFields(&s)
	out := make([]db2access.Assign, 0, len(nonKey))
	for _, c := range nonKey {
		out = append(out, db2access.Assign{Column: c, Value: *f[c]})
	}
	return out
}

// Last implements ports.SupplierRepository.
func (r *Db2SupplierRepository) Last(ctx context.Context) (cobolnum.Dec, bool, error) {
	rows, err := r.query(ctx, "readp", db2access.Select{
		Table: r.table, Columns: []string{colSup},
		OrderBy: []db2access.Order{{Column: colSup, Desc: true}},
		Limit:   1,
	})
	if err != nil || len(rows) == 0 {
		return cobolnum.Dec{}, false, err
	}
	sup, err := supOf(rows[0])
	return sup, err == nil, err
}

// Insert implements ports.SupplierRepository.
func (r *Db2SupplierRepository) Insert(ctx context.Context, rec domain.Supplier) error {
	st, err := r.table.Insert(append([]db2access.Assign{{Column: colSup, Value: rec.Sup.Plain()}}, assigns(rec)...))
	if err != nil {
		return mapErr("write", err)
	}
	_, err = r.write(ctx, "write", st)
	return err
}

// guard is the WHERE of an optimistic write: the key and every column of the image.
func guard(was domain.Supplier) []db2access.Cond {
	f := textFields(&was)
	conds := []db2access.Cond{{Column: colSup, Op: db2access.Eq, Value: was.Sup.Plain()}}
	for _, c := range nonKey {
		conds = append(conds, db2access.Cond{Column: c, Op: db2access.Eq, Value: *f[c]})
	}
	return conds
}

// Update implements ports.SupplierRepository.
func (r *Db2SupplierRepository) Update(ctx context.Context, was, now domain.Supplier) (bool, error) {
	st, err := r.table.Update(assigns(now), guard(was))
	if err != nil {
		return false, mapErr("update", err)
	}
	n, err := r.write(ctx, "update", st)
	return n > 0, err
}

// Delete implements ports.SupplierRepository.
func (r *Db2SupplierRepository) Delete(ctx context.Context, was domain.Supplier) (bool, error) {
	st, err := r.table.Delete(guard(was))
	if err != nil {
		return false, mapErr("delete", err)
	}
	n, err := r.write(ctx, "delete", st)
	return n > 0, err
}

// Ping implements ports.SupplierRepository.
func (r *Db2SupplierRepository) Ping(ctx context.Context) error {
	_, err := r.query(ctx, "ping", db2access.Select{Table: r.table, Columns: []string{colSup}, Limit: 1})
	return err
}
