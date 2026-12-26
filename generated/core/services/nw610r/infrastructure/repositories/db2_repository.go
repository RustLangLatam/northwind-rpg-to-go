// Package repositories implements the ports over the customer's existing Db2 tables
// through milton_prism/pkg/db2access and nothing else.
package repositories

import (
	"context"
	"errors"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/core/services/nw610r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

var tracer = otel.Tracer("nw610r/db2")

// CompanyDataArea is the *CHAR(40) data area NWCOMP that NW620R reads with IN COMPNM.
// PORT-NOTE: [Data area NWCOMP is read from the connection library] The RPG DEFINE names
// no library (*LIBL); the port reads it from DB2_LIBRARY, where the tables live. Assumed,
// not measured: an operator who keeps it elsewhere changes DB2_LIBRARY or the area's place.
const (
	companyArea    = "NWCOMP"
	companyAreaLen = 40
)

// DB2 is the OrderRepository over a connection held by a svcruntime.Holder.
type DB2 struct {
	holder *svcruntime.Holder[*db2access.Store]
	cfg    db2access.Config
	t      Tables
	// beforeUpdate runs between CANORD's read and its UPDATE: a seam for the test of the
	// optimistic update (another job changes the order there).
	beforeUpdate func()
}

var _ ports.OrderRepository = (*DB2)(nil)

// NewDB2 builds the repository. The holder owns the connection.
func NewDB2(holder *svcruntime.Holder[*db2access.Store], cfg db2access.Config, t Tables) *DB2 {
	return &DB2{holder: holder, cfg: cfg, t: t}
}

// do runs fn with the connected store inside a span of the datastore call.
func (r *DB2) do(ctx context.Context, op string, fn func(context.Context, *db2access.Store) error) error {
	ctx, span := tracer.Start(ctx, "db2."+op)
	defer span.End()
	err := r.holder.Do(func(s *db2access.Store) error { return fn(ctx, s) })
	if err != nil {
		span.SetStatus(codes.Error, op+" failed")
		return MapError(err)
	}
	return nil
}

// MapError turns a store failure into the domain's kinds. The cause stays in the chain
// (never in the public message).
func MapError(err error) error {
	if err == nil {
		return nil
	}
	var dbErr *db2access.Error
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, svcruntime.ErrNotReady):
		return domainerr.Wrap(domainerr.Unavailable, "the Db2 store is not connected", err)
	case errors.Is(err, db2access.ErrTooManyRows), errors.Is(err, db2access.ErrResultTooLarge),
		errors.Is(err, db2access.ErrResultMemoryBusy), errors.Is(err, db2access.ErrLimitTooLarge):
		return domainerr.Wrap(domainerr.ResourceExhausted, domain.CodeStoreRefused+": the read is larger than the store allows", err)
	case errors.As(err, &dbErr):
		switch dbErr.SQLState {
		case db2access.SQLStateNotRepresentable, db2access.SQLStateInvalidText,
			db2access.SQLStateUnverifiableText, db2access.SQLStateBinaryTooLong:
			return domainerr.Wrap(domainerr.InvalidArgument, domain.CodeInvalidCharacter+": a character is not valid for the column's CCSID", err)
		}
		switch {
		case dbErr.Retryable():
			return domainerr.Wrap(domainerr.Aborted, domain.CodeOrderChanged+": the record is locked by another job; retry", err)
		case strings.HasPrefix(dbErr.SQLState, "08"), strings.HasPrefix(dbErr.SQLState, "57"), strings.HasPrefix(dbErr.SQLState, "58"):
			return domainerr.Wrap(domainerr.Unavailable, "the Db2 store cannot be reached", err)
		}
	}
	return err
}

func dec(r db2access.Row, name string) (cobolnum.Dec, error) {
	ex, err := r.Exact(name)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	if !ex.HasDec {
		return cobolnum.Dec{}, errors.New("repositories: decimal column wider than 31 digits")
	}
	return ex.Dec, nil
}

// rowReader collects the first error of a sequence of column reads.
type rowReader struct {
	row db2access.Row
	err error
}

func (c *rowReader) text(name string) string {
	if c.err != nil {
		return ""
	}
	s, err := c.row.Text(name)
	c.err = err
	return s
}

func (c *rowReader) dec(name string) cobolnum.Dec {
	if c.err != nil {
		return cobolnum.Dec{}
	}
	d, err := dec(c.row, name)
	c.err = err
	return d
}

// ListOrders is LODSFL's read: all orders ascending, or one customer's newest first.
func (r *DB2) ListOrders(ctx context.Context, customer string, all bool, limit int) ([]domain.OrderHeader, error) {
	var out []domain.OrderHeader
	err := r.do(ctx, "list_orders", func(ctx context.Context, s *db2access.Store) error {
		sel := db2access.Select{
			Table:   r.t.Ordhdr,
			Columns: []string{"OHORD#", "OHCUST", "OHODAT", "OHSTAT", "OHTOTL"},
			OrderBy: []db2access.Order{{Column: "OHORD#", Desc: !all}},
			Limit:   limit,
		}
		if !all {
			sel.Where = []db2access.Cond{{Column: "OHCUST", Op: db2access.Eq, Value: domain.Fit(domain.CustLen, customer)}}
		}
		rows, err := s.Query(ctx, sel)
		if err != nil {
			return err
		}
		out = make([]domain.OrderHeader, 0, len(rows))
		for _, row := range rows {
			c := rowReader{row: row}
			h := domain.OrderHeader{Order: c.dec("OHORD#"), Customer: c.text("OHCUST"), Ordered: c.dec("OHODAT"),
				Status: c.text("OHSTAT"), Total: c.dec("OHTOTL")}
			if c.err != nil {
				return c.err
			}
			out = append(out, h)
		}
		return nil
	})
	return out, err
}

var headerColumns = []string{"OHORD#", "OHCUST", "OHODAT", "OHRDAT", "OHSDAT", "OHSHPV", "OHFRT", "OHSNAM",
	"OHSADR", "OHSCTY", "OHSPST", "OHSCNT", "OHTOTL", "OHSTAT"}

func readHeader(row db2access.Row) (domain.OrderHeader, error) {
	c := rowReader{row: row}
	h := domain.OrderHeader{
		Order: c.dec("OHORD#"), Customer: c.text("OHCUST"), Ordered: c.dec("OHODAT"), Required: c.dec("OHRDAT"),
		Shipped: c.dec("OHSDAT"), ShipVia: c.text("OHSHPV"), Freight: c.dec("OHFRT"), ShipName: c.text("OHSNAM"),
		ShipAddr: c.text("OHSADR"), ShipCity: c.text("OHSCTY"), ShipPost: c.text("OHSPST"), ShipCnty: c.text("OHSCNT"),
		Total: c.dec("OHTOTL"), Status: c.text("OHSTAT"),
	}
	return h, c.err
}

// GetOrder is CHAIN ORDHDR.
func (r *DB2) GetOrder(ctx context.Context, order cobolnum.Dec) (domain.OrderHeader, bool, error) {
	var h domain.OrderHeader
	var found bool
	err := r.do(ctx, "get_order", func(ctx context.Context, s *db2access.Store) error {
		rows, err := s.Query(ctx, db2access.Select{Table: r.t.Ordhdr, Columns: headerColumns, Limit: 1,
			Where: []db2access.Cond{{Column: "OHORD#", Op: db2access.Eq, Value: order}}})
		if err != nil || len(rows) == 0 {
			return err
		}
		found = true
		h, err = readHeader(rows[0])
		return err
	})
	return h, found, err
}

// OrderLines is SETLL/READE ORDDTL: the lines of one order by ODLIN#.
func (r *DB2) OrderLines(ctx context.Context, order cobolnum.Dec) ([]domain.OrderLine, error) {
	var out []domain.OrderLine
	err := r.do(ctx, "order_lines", func(ctx context.Context, s *db2access.Store) error {
		rows, err := s.Query(ctx, db2access.Select{
			Table:   r.t.Orddtl,
			Columns: []string{"ODLIN#", "ODPRD#", "ODQTY", "ODPRIC", "ODDISC"},
			Where:   []db2access.Cond{{Column: "ODORD#", Op: db2access.Eq, Value: order}},
			OrderBy: []db2access.Order{{Column: "ODLIN#"}},
			Limit:   domain.LinMaxRows, // ODLIN# is 3P 0: 0..999
		})
		if err != nil {
			return err
		}
		for _, row := range rows {
			c := rowReader{row: row}
			l := domain.OrderLine{Line: c.dec("ODLIN#"), Product: c.dec("ODPRD#"), Quantity: c.dec("ODQTY"),
				Price: c.dec("ODPRIC"), Discount: c.dec("ODDISC")}
			if c.err != nil {
				return c.err
			}
			out = append(out, l)
		}
		return nil
	})
	return out, err
}

func (r *DB2) name(ctx context.Context, op string, t db2access.Table, keyCol, nameCol string, key any) (string, bool, error) {
	var name string
	var found bool
	err := r.do(ctx, op, func(ctx context.Context, s *db2access.Store) error {
		rows, err := s.Query(ctx, db2access.Select{Table: t, Columns: []string{nameCol}, Limit: 1,
			Where: []db2access.Cond{{Column: keyCol, Op: db2access.Eq, Value: key}}})
		if err != nil || len(rows) == 0 {
			return err
		}
		found = true
		name, err = rows[0].Text(nameCol)
		return err
	})
	return name, found, err
}

// CustomerName is CHAIN CUSMST.
func (r *DB2) CustomerName(ctx context.Context, customer string) (string, bool, error) {
	return r.name(ctx, "customer", r.t.Cusmst, "CMCUST", "CMNAME", domain.Fit(domain.CustLen, customer))
}

// ProductName is CHAIN PRDMST.
func (r *DB2) ProductName(ctx context.Context, product cobolnum.Dec) (string, bool, error) {
	return r.name(ctx, "product", r.t.Prdmst, "PMPRD#", "PMNAME", product)
}

// CompanyName is IN COMPNM.
func (r *DB2) CompanyName(ctx context.Context) (string, error) {
	var v string
	err := r.do(ctx, "company", func(ctx context.Context, s *db2access.Store) error {
		var err error
		v, err = s.ReadCharDataArea(ctx, db2access.CharDataArea{Library: r.cfg.Library, Name: companyArea, Length: companyAreaLen})
		return err
	})
	return v, err
}

type queryFn func(context.Context, db2access.Select) ([]db2access.Row, error)
type execFn func(context.Context, db2access.Stmt) (int64, error)

// CancelOrder is CANORD. Under a commit mode above *NONE it runs in one unit of work.
// PORT-NOTE: [The CANORD record lock is an optimistic update] The RPG CHAINs ORDHDR with
// a lock and UPDATEs it a few statements later in the same call. The port reads the
// status and updates OHSTAT WHERE the key and the status it read still hold: another job
// that changed the order in between makes 0 rows affected and the call Aborted, where the
// 5250 job would have waited for the lock. Declared deviation, tested.
func (r *DB2) CancelOrder(ctx context.Context, order cobolnum.Dec) (domain.CancelResult, error) {
	res := domain.CancelNotFound
	err := r.do(ctx, "cancel_order", func(ctx context.Context, s *db2access.Store) error {
		run := func(q queryFn, x execFn) error {
			rows, err := q(ctx, db2access.Select{Table: r.t.Ordhdr, Columns: []string{"OHORD#", "OHSTAT"}, Limit: 1,
				Where: []db2access.Cond{{Column: "OHORD#", Op: db2access.Eq, Value: order}}})
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				res = domain.CancelNotFound
				return nil
			}
			stat, err := rows[0].Text("OHSTAT")
			if err != nil {
				return err
			}
			if stat == "S" {
				res = domain.CancelShipped
				return nil
			}
			if r.beforeUpdate != nil {
				r.beforeUpdate()
			}
			upd, err := r.t.Ordhdr.Update(
				[]db2access.Assign{{Column: "OHSTAT", Value: "C"}},
				[]db2access.Cond{
					{Column: "OHORD#", Op: db2access.Eq, Value: order},
					{Column: "OHSTAT", Op: db2access.Eq, Value: stat},
				})
			if err != nil {
				return err
			}
			n, err := x(ctx, upd)
			if err != nil {
				return err
			}
			if n == 0 {
				return domainerr.New(domainerr.Aborted, domain.CodeOrderChanged+": the order was changed by another job; retry")
			}
			res = domain.CancelDone
			return nil
		}
		if r.cfg.CommitMode.Transactional() {
			return s.InTx(ctx, func(tx *db2access.Tx) error { return run(tx.Query, tx.Exec) })
		}
		return run(s.Query, s.Exec)
	})
	return res, err
}

// Ping is the readiness probe: the store is connected and answers a one-row read.
func (r *DB2) Ping(ctx context.Context) error {
	if err := r.holder.Ready(ctx); err != nil {
		return err
	}
	return r.do(ctx, "ping", func(ctx context.Context, s *db2access.Store) error {
		_, err := s.Query(ctx, db2access.Select{Table: r.t.Cusmst, Columns: []string{"CMCUST"}, Limit: 1})
		return err
	})
}

// SetBeforeUpdateHook installs fn between the read and the UPDATE of CancelOrder. It is
// for tests of the optimistic update: production wiring never calls it.
func (r *DB2) SetBeforeUpdateHook(fn func()) { r.beforeUpdate = fn }
