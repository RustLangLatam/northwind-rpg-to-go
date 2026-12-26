// Package repositories implements the NW200R ports over Db2 for i through
// milton_prism/pkg/db2access, on the customer's existing EMPMST and EMPNOT tables.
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

	"milton_prism/core/services/nw200r/domain"
	"milton_prism/core/services/nw200r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

// Tables are the two tables this service writes (EMPMST, EMPNOT).
type Tables struct {
	Emp  db2access.Table
	Note db2access.Table
}

// All lists the tables for db2access.Open (every written table must be journaled).
func (t Tables) All() []db2access.Table { return []db2access.Table{t.Emp, t.Note} }

// NewTables declares the tables with the columns and types of the schema facts. Every
// DDS field is NOT NULL WITH DEFAULT (blanks, zeros).
func NewTables(schema string) (Tables, error) {
	var firstErr error
	col := func(name, typ, dft string) db2access.Column {
		c, err := db2access.ColumnFromFacts(name, typ, "NOT_NULL", true, dft)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return c
	}
	emp, err := db2access.NewTable(schema, "EMPMST",
		col("EMEMP#", "DECIMAL(5, 0)", "ZEROS"),
		col("EMLNAM", "CHAR(20)", "BLANKS"),
		col("EMFNAM", "CHAR(10)", "BLANKS"),
		col("EMTITL", "CHAR(30)", "BLANKS"),
		col("EMCRTS", "CHAR(25)", "BLANKS"),
		col("EMBDAT", "DECIMAL(8, 0)", "ZEROS"),
		col("EMHDAT", "DECIMAL(8, 0)", "ZEROS"),
		col("EMADDR", "CHAR(60)", "BLANKS"),
		col("EMCITY", "CHAR(15)", "BLANKS"),
		col("EMREGN", "CHAR(15)", "BLANKS"),
		col("EMPOST", "CHAR(10)", "BLANKS"),
		col("EMCNTY", "CHAR(15)", "BLANKS"),
		col("EMHPHN", "CHAR(24)", "BLANKS"),
		col("EMEXT", "CHAR(4)", "BLANKS"),
		col("EMRPTO", "DECIMAL(5, 0)", "ZEROS"),
		col("EMSTAT", "CHAR(1)", "BLANKS"))
	if firstErr != nil {
		return Tables{}, firstErr
	}
	if err != nil {
		return Tables{}, err
	}
	if emp, err = emp.WithUniqueKey([]string{"EMEMP#"}); err != nil {
		return Tables{}, err
	}
	note, err := db2access.NewTable(schema, "EMPNOT",
		col("ENEMP#", "DECIMAL(5, 0)", "ZEROS"),
		col("ENSEQ", "DECIMAL(3, 0)", "ZEROS"),
		col("ENTEXT", "CHAR(60)", "BLANKS"))
	if firstErr != nil {
		return Tables{}, firstErr
	}
	if err != nil {
		return Tables{}, err
	}
	if note, err = note.WithUniqueKey([]string{"ENEMP#", "ENSEQ"}); err != nil {
		return Tables{}, err
	}
	return Tables{Emp: emp, Note: note}, nil
}

// Employees is the Db2 adapter of ports.Employees.
type Employees struct {
	holder *svcruntime.Holder[*db2access.Store]
	t      Tables
	mode   db2access.CommitMode
}

var _ ports.Employees = (*Employees)(nil)

// NewEmployees builds the adapter over a store holder; mode is DB2_COMMIT_MODE.
func NewEmployees(holder *svcruntime.Holder[*db2access.Store], t Tables, mode db2access.CommitMode) *Employees {
	return &Employees{holder: holder, t: t, mode: mode}
}

var empColumns = []string{"EMEMP#", "EMLNAM", "EMFNAM", "EMTITL", "EMCRTS", "EMBDAT", "EMHDAT", "EMADDR",
	"EMCITY", "EMREGN", "EMPOST", "EMCNTY", "EMHPHN", "EMEXT", "EMRPTO", "EMSTAT"}

func span(ctx context.Context, name string) (context.Context, trace.Span) {
	return otel.Tracer("nw200r/db2").Start(ctx, name)
}

// mapErr turns a store failure into the domain's classified error.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, svcruntime.ErrNotReady) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var dbErr *db2access.Error
	if errors.As(err, &dbErr) {
		switch {
		case dbErr.SQLState == "23505" || dbErr.SQLCode == -803:
			return domainerr.Wrap(domainerr.AlreadyExists, "the record already exists", err)
		case dbErr.SQLState == db2access.SQLStateNotRepresentable:
			return domainerr.Wrap(domainerr.InvalidArgument, "a character in the input cannot be stored in the file's CCSID", err)
		case dbErr.Retryable():
			return domainerr.Wrap(domainerr.Aborted, "the record is locked by another job; retry", err)
		}
		return domainerr.Wrap(domainerr.Unavailable, "the employee file is unavailable", err)
	}
	if errors.Is(err, db2access.ErrLimitTooLarge) || errors.Is(err, db2access.ErrTooManyRows) ||
		errors.Is(err, db2access.ErrResultTooLarge) || errors.Is(err, db2access.ErrResultMemoryBusy) {
		return domainerr.Wrap(domainerr.ResourceExhausted, "the read is larger than the service allows", err)
	}
	return err
}

func (r *Employees) query(ctx context.Context, name string, sel db2access.Select) (rows []db2access.Row, err error) {
	ctx, sp := span(ctx, name)
	defer func() {
		if err != nil {
			sp.SetStatus(codes.Error, "db2 query failed")
		}
		sp.End()
	}()
	err = r.holder.Do(func(s *db2access.Store) error {
		var qerr error
		rows, qerr = s.Query(ctx, sel)
		return qerr
	})
	return rows, mapErr(err)
}

// unit runs writes: in one unit of work under a commit mode above *NONE, statement by
// statement under *NONE.
type unit interface {
	Exec(ctx context.Context, st db2access.Stmt) (int64, error)
}

func (r *Employees) write(ctx context.Context, name string, fn func(u unit) error) (err error) {
	ctx, sp := span(ctx, name)
	defer func() {
		if err != nil {
			sp.SetStatus(codes.Error, "db2 write failed")
		}
		sp.End()
	}()
	err = r.holder.Do(func(s *db2access.Store) error {
		if r.mode.Transactional() {
			return s.InTx(ctx, func(tx *db2access.Tx) error { return fn(tx) })
		}
		return fn(s)
	})
	return mapErr(err)
}

func decOf(row db2access.Row, col string) (cobolnum.Dec, error) {
	e, err := row.Exact(col)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	if !e.HasDec {
		return cobolnum.Dec{}, fmt.Errorf("column %s has no decimal value", col)
	}
	return e.Dec, nil
}

func employeeOf(row db2access.Row) (domain.Employee, error) {
	var e domain.Employee
	var err error
	texts := []struct {
		col string
		to  *string
	}{{"EMLNAM", &e.Lnam}, {"EMFNAM", &e.Fnam}, {"EMTITL", &e.Titl}, {"EMCRTS", &e.Crts}, {"EMADDR", &e.Addr},
		{"EMCITY", &e.City}, {"EMREGN", &e.Regn}, {"EMPOST", &e.Post}, {"EMCNTY", &e.Cnty}, {"EMHPHN", &e.Hphn},
		{"EMEXT", &e.Ext}, {"EMSTAT", &e.Stat}}
	for _, t := range texts {
		if *t.to, err = row.Text(t.col); err != nil {
			return domain.Employee{}, domainerr.Wrap(domainerr.Internal, "employee record unreadable", err)
		}
	}
	decs := []struct {
		col string
		to  *cobolnum.Dec
	}{{"EMEMP#", &e.Emp}, {"EMBDAT", &e.BDat}, {"EMHDAT", &e.HDat}, {"EMRPTO", &e.RptTo}}
	for _, d := range decs {
		if *d.to, err = decOf(row, d.col); err != nil {
			return domain.Employee{}, domainerr.Wrap(domainerr.Internal, "employee record unreadable", err)
		}
	}
	return e, nil
}

// Get implements ports.Employees.
func (r *Employees) Get(ctx context.Context, emp cobolnum.Dec) (domain.Employee, bool, error) {
	rows, err := r.query(ctx, "db2.chain.EMPMST", db2access.Select{Table: r.t.Emp, Columns: empColumns,
		Where: []db2access.Cond{{Column: "EMEMP#", Op: db2access.Eq, Value: emp}}, Limit: 1})
	if err != nil {
		return domain.Employee{}, false, err
	}
	if len(rows) == 0 {
		return domain.Employee{}, false, nil
	}
	rec, err := employeeOf(rows[0])
	return rec, err == nil, err
}

// Highest implements ports.Employees.
func (r *Employees) Highest(ctx context.Context) (domain.Employee, bool, error) {
	rows, err := r.query(ctx, "db2.readp.EMPMST", db2access.Select{Table: r.t.Emp, Columns: empColumns,
		OrderBy: []db2access.Order{{Column: "EMEMP#", Desc: true}}, Limit: 1})
	if err != nil {
		return domain.Employee{}, false, err
	}
	if len(rows) == 0 {
		return domain.Employee{}, false, nil
	}
	rec, err := employeeOf(rows[0])
	return rec, err == nil, err
}

// Page implements ports.Employees. EMPMSTL1 is keyed by EMLNAM, EMFNAM with no UNIQUE:
// records with equal keys come in arrival order (FIFO, the DDS default).
func (r *Employees) Page(ctx context.Context, pos string, skip, count int) ([]domain.ListRow, bool, error) {
	sel := db2access.Select{Table: r.t.Emp, Columns: []string{"EMEMP#", "EMLNAM", "EMFNAM", "EMTITL"},
		OrderBy: []db2access.Order{{Column: "EMLNAM"}, {Column: "EMFNAM"}, db2access.ByArrival},
		Limit:   skip + count}
	if strings.TrimRight(pos, " ") != "" {
		sel.Where = []db2access.Cond{{Column: "EMLNAM", Op: db2access.Ge, Value: strings.TrimRight(pos, " ")}}
	}
	rows, err := r.query(ctx, "db2.read.EMPMSTL1", sel)
	if err != nil {
		return nil, false, err
	}
	if len(rows) <= skip {
		return nil, true, nil
	}
	rows = rows[skip:]
	out := make([]domain.ListRow, 0, len(rows))
	for _, row := range rows {
		var lr domain.ListRow
		if lr.Emp, err = decOf(row, "EMEMP#"); err != nil {
			return nil, false, domainerr.Wrap(domainerr.Internal, "employee record unreadable", err)
		}
		for _, t := range []struct {
			col string
			to  *string
		}{{"EMLNAM", &lr.Lnam}, {"EMFNAM", &lr.Fnam}, {"EMTITL", &lr.Titl}} {
			if *t.to, err = row.Text(t.col); err != nil {
				return nil, false, domainerr.Wrap(domainerr.Internal, "employee record unreadable", err)
			}
		}
		out = append(out, lr)
	}
	return out, len(out) < count, nil
}

func assigns(e domain.Employee, withKey bool) []db2access.Assign {
	a := []db2access.Assign{}
	if withKey {
		a = append(a, db2access.Assign{Column: "EMEMP#", Value: e.Emp})
	}
	return append(a,
		db2access.Assign{Column: "EMLNAM", Value: e.Lnam},
		db2access.Assign{Column: "EMFNAM", Value: e.Fnam},
		db2access.Assign{Column: "EMTITL", Value: e.Titl},
		db2access.Assign{Column: "EMCRTS", Value: e.Crts},
		db2access.Assign{Column: "EMBDAT", Value: e.BDat},
		db2access.Assign{Column: "EMHDAT", Value: e.HDat},
		db2access.Assign{Column: "EMADDR", Value: e.Addr},
		db2access.Assign{Column: "EMCITY", Value: e.City},
		db2access.Assign{Column: "EMREGN", Value: e.Regn},
		db2access.Assign{Column: "EMPOST", Value: e.Post},
		db2access.Assign{Column: "EMCNTY", Value: e.Cnty},
		db2access.Assign{Column: "EMHPHN", Value: e.Hphn},
		db2access.Assign{Column: "EMEXT", Value: e.Ext},
		db2access.Assign{Column: "EMRPTO", Value: e.RptTo},
		db2access.Assign{Column: "EMSTAT", Value: e.Stat})
}

// originalWhere is the key and every column value of the image the screen showed.
func originalWhere(e domain.Employee) []db2access.Cond {
	a := assigns(e, true)
	w := make([]db2access.Cond, 0, len(a))
	for _, x := range a {
		w = append(w, db2access.Cond{Column: x.Column, Op: db2access.Eq, Value: x.Value})
	}
	return w
}

// Insert implements ports.Employees.
func (r *Employees) Insert(ctx context.Context, rec domain.Employee) error {
	st, err := r.t.Emp.Insert(assigns(rec, true))
	if err != nil {
		return domainerr.Wrap(domainerr.InvalidArgument, "the employee record cannot be written", err)
	}
	return r.write(ctx, "db2.write.EMPMST", func(u unit) error {
		_, err := u.Exec(ctx, st)
		return err
	})
}

// UpdateIfUnchanged implements ports.Employees.
func (r *Employees) UpdateIfUnchanged(ctx context.Context, orig, upd domain.Employee) (bool, error) {
	set := assigns(upd, false)
	set = set[:len(set)-1] // EMSTAT is not changed by MOVFIL
	st, err := r.t.Emp.Update(set, originalWhere(orig))
	if err != nil {
		return false, domainerr.Wrap(domainerr.InvalidArgument, "the employee record cannot be written", err)
	}
	var n int64
	err = r.write(ctx, "db2.update.EMPMST", func(u unit) error {
		var e error
		n, e = u.Exec(ctx, st)
		return e
	})
	return n > 0, err
}

// DeleteIfUnchanged implements ports.Employees.
func (r *Employees) DeleteIfUnchanged(ctx context.Context, orig domain.Employee) (bool, error) {
	st, err := r.t.Emp.Delete(originalWhere(orig))
	if err != nil {
		return false, domainerr.Wrap(domainerr.InvalidArgument, "the employee record cannot be deleted", err)
	}
	var n int64
	err = r.write(ctx, "db2.delete.EMPMST", func(u unit) error {
		var e error
		n, e = u.Exec(ctx, st)
		return e
	})
	return n > 0, err
}

// Notes implements ports.Employees. ENSEQ is 3,0 (at most 1999 lines per employee).
func (r *Employees) Notes(ctx context.Context, emp cobolnum.Dec, n int) ([]domain.Note, error) {
	rows, err := r.query(ctx, "db2.reade.EMPNOT", db2access.Select{Table: r.t.Note,
		Where:   []db2access.Cond{{Column: "ENEMP#", Op: db2access.Eq, Value: emp}},
		OrderBy: []db2access.Order{{Column: "ENSEQ"}}, Limit: n})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Note, 0, len(rows))
	for _, row := range rows {
		var nt domain.Note
		if nt.Seq, err = decOf(row, "ENSEQ"); err != nil {
			return nil, domainerr.Wrap(domainerr.Internal, "note record unreadable", err)
		}
		if nt.Text, err = row.Text("ENTEXT"); err != nil {
			return nil, domainerr.Wrap(domainerr.Internal, "note record unreadable", err)
		}
		out = append(out, nt)
	}
	return out, nil
}

// ReplaceNotes implements ports.Employees.
func (r *Employees) ReplaceNotes(ctx context.Context, emp cobolnum.Dec, lines []domain.Note) error {
	del, err := r.t.Note.Delete([]db2access.Cond{{Column: "ENEMP#", Op: db2access.Eq, Value: emp}})
	if err != nil {
		return domainerr.Wrap(domainerr.InvalidArgument, "the notes cannot be deleted", err)
	}
	ins := make([]db2access.Stmt, 0, len(lines))
	for _, l := range lines {
		st, err := r.t.Note.Insert([]db2access.Assign{{Column: "ENEMP#", Value: emp},
			{Column: "ENSEQ", Value: l.Seq}, {Column: "ENTEXT", Value: l.Text}})
		if err != nil {
			return domainerr.Wrap(domainerr.InvalidArgument, "the notes cannot be written", err)
		}
		ins = append(ins, st)
	}
	return r.write(ctx, "db2.replace.EMPNOT", func(u unit) error {
		if _, err := u.Exec(ctx, del); err != nil {
			return err
		}
		for _, st := range ins {
			if _, err := u.Exec(ctx, st); err != nil {
				return err
			}
		}
		return nil
	})
}

// Ping implements ports.Employees: one row of EMPMST.
func (r *Employees) Ping(ctx context.Context) error {
	_, err := r.query(ctx, "db2.ping", db2access.Select{Table: r.t.Emp, Columns: []string{"EMEMP#"}, Limit: 1})
	return err
}
