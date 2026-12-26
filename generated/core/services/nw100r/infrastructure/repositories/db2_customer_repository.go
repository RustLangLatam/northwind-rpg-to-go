// Package repositories holds the adapters of the ports: CUSMST through db2access.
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

	"milton_prism/core/services/nw100r/domain"
	"milton_prism/core/services/nw100r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

// CusmstColumns are the columns of CUSMST as the schema facts declare them: DDS fields
// without ALWNULL, NOT NULL WITH DEFAULT blanks or zeros.
var cusmstColumns = []struct{ name, typ, dft string }{
	{"CMCUST", "CHAR(5)", "BLANKS"},
	{"CMNAME", "CHAR(40)", "BLANKS"},
	{"CMCONT", "CHAR(30)", "BLANKS"},
	{"CMTITL", "CHAR(30)", "BLANKS"},
	{"CMADDR", "CHAR(60)", "BLANKS"},
	{"CMCITY", "CHAR(15)", "BLANKS"},
	{"CMREGN", "CHAR(15)", "BLANKS"},
	{"CMPOST", "CHAR(10)", "BLANKS"},
	{"CMCNTY", "CHAR(15)", "BLANKS"},
	{"CMPHON", "CHAR(24)", "BLANKS"},
	{"CMFAX", "CHAR(24)", "BLANKS"},
	{"CMSTAT", "CHAR(1)", "BLANKS"},
	{"CMCRDT", "NUMERIC(6, 0)", "ZEROS"},
	{"CMCHDT", "NUMERIC(6, 0)", "ZEROS"},
	{"CMCHUS", "CHAR(10)", "BLANKS"},
}

// NewCusmstTable declares CUSMST in schema (the connection's library); CMCUST is its
// unique key (DDS K with UNIQUE).
func NewCusmstTable(schema string) (db2access.Table, error) {
	cols := make([]db2access.Column, len(cusmstColumns))
	for i, c := range cusmstColumns {
		col, err := db2access.ColumnFromFacts(c.name, c.typ, "NOT_NULL", true, c.dft)
		if err != nil {
			return db2access.Table{}, fmt.Errorf("nw100r: column %s: %w", c.name, err)
		}
		cols[i] = col
	}
	t, err := db2access.NewTable(schema, "CUSMST", cols...)
	if err != nil {
		return db2access.Table{}, fmt.Errorf("nw100r: table CUSMST: %w", err)
	}
	t, err = t.WithUniqueKey([]string{"CMCUST"})
	if err != nil {
		return db2access.Table{}, fmt.Errorf("nw100r: table CUSMST: %w", err)
	}
	return t, nil
}

// DB2CustomerRepository reads and writes CUSMST. NW100R reads CUSMSTL1, the logical file
// by company name, and the physical file by customer.
type DB2CustomerRepository struct {
	store         *svcruntime.Holder[*db2access.Store]
	table         db2access.Table
	transactional bool
}

var _ ports.CustomerRepository = (*DB2CustomerRepository)(nil)

// NewDB2CustomerRepository wires the repository to the store holder. mode is the
// operator's DB2_COMMIT_MODE: under any mode but *NONE a write goes through InTx.
func NewDB2CustomerRepository(store *svcruntime.Holder[*db2access.Store], table db2access.Table, mode db2access.CommitMode) *DB2CustomerRepository {
	return &DB2CustomerRepository{store: store, table: table, transactional: mode.Transactional()}
}

var tracer = otel.Tracer("nw100r/repositories")

func (r *DB2CustomerRepository) span(ctx context.Context, name string) (context.Context, trace.Span) {
	return tracer.Start(ctx, "db2 CUSMST "+name)
}

// mapErr turns a db2access failure into a domain error; the cause stays in the chain.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var de *db2access.Error
	if !errors.As(err, &de) {
		return err
	}
	switch {
	case de.SQLState == db2access.SQLStateNotRepresentable, de.SQLState == db2access.SQLStateUnverifiableText, de.SQLState == db2access.SQLStateInvalidText:
		return domainerr.Wrap(domainerr.InvalidArgument, domain.ErrNotRepresentable().Error(), err)
	case de.SQLState == "23505" || de.SQLCode == -803:
		return domainerr.Wrap(domainerr.AlreadyExists, domain.ErrCustomerExists().Error(), err)
	case de.Retryable():
		return domainerr.Wrap(domainerr.Aborted, "NW1203 Failure_Record_In_Use", err)
	case strings.HasPrefix(de.SQLState, "08"):
		return domainerr.Wrap(domainerr.Unavailable, "NW1204 Failure_Store_Unavailable", err)
	}
	return err
}

func (r *DB2CustomerRepository) query(ctx context.Context, sel db2access.Select) ([]db2access.Row, error) {
	var rows []db2access.Row
	err := r.store.Do(func(s *db2access.Store) error {
		var err error
		rows, err = s.Query(ctx, sel)
		return err
	})
	return rows, mapErr(err)
}

func (r *DB2CustomerRepository) write(ctx context.Context, st db2access.Stmt) (int64, error) {
	var n int64
	err := r.store.Do(func(s *db2access.Store) error {
		if !r.transactional {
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
	return n, mapErr(err)
}

func end(sp trace.Span, err error) {
	if err != nil {
		sp.SetStatus(codes.Error, "failed")
	}
	sp.End()
}

// PORT-NOTE: [The logical file CUSMSTL1 is read as CUSMST ordered by name and arrival] CUSMSTL1 has
// the company name as a non-unique key and no FIFO, LIFO or FCFO keyword, so equal names come back in
// the arrival order of the physical file; the statement orders by CMNAME then RRN (db2access.ByArrival).
// Db2 for i orders by the *HEX sequence, which is the EBCDIC order the RPG key has. The REUSEDLT
// attribute of CUSMST is not in the facts, so that arrival order equals the insertion order is unverified.
// PORT-NOTE: [The 'D' customers are filtered in the statement] The loop skips CMSTAT = 'D' without
// counting it toward SFLSIZ, so WHERE CMSTAT <> 'D' with FETCH FIRST 500 ROWS reads the same rows.
// ListFrom is SETLL CUSMST1 followed by READ, skipping the customers with status 'D'.
// The logical file has the company name as a non-unique key, so equal names come in the
// arrival order of the physical file. The rows are cut at limit (SFLSIZ).
func (r *DB2CustomerRepository) ListFrom(ctx context.Context, key string, limit int) (_ []domain.Customer, err error) {
	ctx, sp := r.span(ctx, "list")
	defer func() { end(sp, err) }()
	rows, err := r.query(ctx, db2access.Select{
		Table:   r.table,
		Columns: []string{"CMCUST", "CMNAME", "CMCITY", "CMCNTY"},
		Where: []db2access.Cond{
			{Column: "CMNAME", Op: db2access.Ge, Value: key},
			{Column: "CMSTAT", Op: db2access.Ne, Value: "D"},
		},
		OrderBy: []db2access.Order{{Column: "CMNAME"}, db2access.ByArrival},
		Limit:   limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.Customer, 0, len(rows))
	for _, row := range rows {
		c := domain.Customer{}
		for col, dst := range map[string]*string{"CMCUST": &c.Cust, "CMNAME": &c.Name, "CMCITY": &c.City, "CMCNTY": &c.Cnty} {
			v, err := row.Text(col)
			if err != nil {
				return nil, fmt.Errorf("nw100r: read CUSMST %s: %w", col, err)
			}
			*dst = strings.TrimRight(v, " ")
		}
		out = append(out, c)
	}
	return out, nil
}

// PORT-NOTE: [A lock timeout is Aborted] CHAIN on an update file waits for a record lock and the program
// has no error indicator for it (MSG(7) "Record in use by another user" is never shown); a Db2 lock
// timeout or deadlock is answered Aborted and the client may repeat the key.
// Get is CHAIN on CMCUST.
func (r *DB2CustomerRepository) Get(ctx context.Context, cust string) (_ domain.Customer, _ bool, err error) {
	ctx, sp := r.span(ctx, "get")
	defer func() { end(sp, err) }()
	rows, err := r.query(ctx, db2access.Select{
		Table:   r.table,
		Where:   []db2access.Cond{{Column: "CMCUST", Op: db2access.Eq, Value: strings.TrimRight(cust, " ")}},
		OrderBy: []db2access.Order{{Column: "CMCUST"}},
		Limit:   1,
	})
	if err != nil || len(rows) == 0 {
		return domain.Customer{}, false, err
	}
	c, err := decode(rows[0])
	if err != nil {
		return domain.Customer{}, false, err
	}
	return c, true, nil
}

func decode(row db2access.Row) (domain.Customer, error) {
	var c domain.Customer
	text := map[string]*string{
		"CMCUST": &c.Cust, "CMNAME": &c.Name, "CMCONT": &c.Cont, "CMTITL": &c.Titl, "CMADDR": &c.Addr,
		"CMCITY": &c.City, "CMREGN": &c.Regn, "CMPOST": &c.Post, "CMCNTY": &c.Cnty, "CMPHON": &c.Phon,
		"CMFAX": &c.Fax, "CMSTAT": &c.Stat, "CMCHUS": &c.ChUs,
	}
	for col, dst := range text {
		v, err := row.Text(col)
		if err != nil {
			return domain.Customer{}, fmt.Errorf("nw100r: read CUSMST %s: %w", col, err)
		}
		*dst = strings.TrimRight(v, " ")
	}
	for col, dst := range map[string]*cobolnum.Dec{"CMCRDT": &c.CrDt, "CMCHDT": &c.ChDt} {
		e, err := row.Exact(col)
		if err != nil || !e.HasDec {
			return domain.Customer{}, fmt.Errorf("nw100r: read CUSMST %s: not a 6,0 number", col)
		}
		*dst = e.Dec
	}
	return c, nil
}

func assigns(c domain.Customer) []db2access.Assign {
	return []db2access.Assign{
		{Column: "CMCUST", Value: c.Cust}, {Column: "CMNAME", Value: c.Name}, {Column: "CMCONT", Value: c.Cont},
		{Column: "CMTITL", Value: c.Titl}, {Column: "CMADDR", Value: c.Addr}, {Column: "CMCITY", Value: c.City},
		{Column: "CMREGN", Value: c.Regn}, {Column: "CMPOST", Value: c.Post}, {Column: "CMCNTY", Value: c.Cnty},
		{Column: "CMPHON", Value: c.Phon}, {Column: "CMFAX", Value: c.Fax}, {Column: "CMSTAT", Value: c.Stat},
		{Column: "CMCRDT", Value: c.CrDt}, {Column: "CMCHDT", Value: c.ChDt}, {Column: "CMCHUS", Value: c.ChUs},
	}
}

// Insert is WRITE CUSMSTR.
func (r *DB2CustomerRepository) Insert(ctx context.Context, c domain.Customer) (err error) {
	ctx, sp := r.span(ctx, "insert")
	defer func() { end(sp, err) }()
	st, err := r.table.Insert(assigns(c))
	if err != nil {
		return mapErr(err)
	}
	_, err = r.write(ctx, st)
	return err
}

// UpdateIfUnchanged is UPDATE CUSMSTR made optimistic: the WHERE holds the key and every
// column value the screen showed, so a record another job changed or deleted matches no row.
func (r *DB2CustomerRepository) UpdateIfUnchanged(ctx context.Context, read, next domain.Customer) (_ bool, err error) {
	ctx, sp := r.span(ctx, "update")
	defer func() { end(sp, err) }()
	var where []db2access.Cond
	for _, a := range assigns(read) {
		where = append(where, db2access.Cond{Column: a.Column, Op: db2access.Eq, Value: a.Value})
	}
	st, err := r.table.Update(assigns(next)[1:], where) // CMCUST is the key and does not change
	if err != nil {
		return false, mapErr(err)
	}
	n, err := r.write(ctx, st)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Ping reads one key.
func (r *DB2CustomerRepository) Ping(ctx context.Context) (err error) {
	ctx, sp := r.span(ctx, "ping")
	defer func() { end(sp, err) }()
	_, err = r.query(ctx, db2access.Select{Table: r.table, Columns: []string{"CMCUST"},
		OrderBy: []db2access.Order{{Column: "CMCUST"}}, Limit: 1})
	return err
}
