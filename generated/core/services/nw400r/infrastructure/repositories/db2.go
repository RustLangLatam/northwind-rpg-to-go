package repositories

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/RustLangLatam/cobolnum-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw400r/domain"
	"milton_prism/core/services/nw400r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/rpgops"
)

// StoreSource hands out the Db2 store; *svcruntime.Holder[*db2access.Store] is one.
type StoreSource interface {
	Do(fn func(*db2access.Store) error) error
}

// DataAreaWait is how long IncrementDataArea waits for the lock of NWNXTPRD.
const DataAreaWait = 5 * time.Second

// Db2 implements ports.Products and ports.ProductCounter.
type Db2 struct {
	src     StoreSource
	t       Tables
	mode    db2access.CommitMode
	ccsid   int
	area    db2access.DataArea
	pricPic cobolnum.Pic
}

var (
	_ ports.Products       = (*Db2)(nil)
	_ ports.ProductCounter = (*Db2)(nil)
)

// New builds the repository. dataAreaLibrary is DATA_AREA_LIBRARY_NWNXTPRD (default NWLEGDTA).
func New(src StoreSource, t Tables, cfg db2access.Config, dataAreaLibrary string) (*Db2, error) {
	pic, err := rpgops.NewPic(9, 2)
	if err != nil {
		return nil, err
	}
	return &Db2{src: src, t: t, mode: cfg.CommitMode, ccsid: cfg.CCSID, pricPic: pic,
		area: db2access.DataArea{Library: dataAreaLibrary, Name: "NWNXTPRD", Digits: 5, Scale: 0}}, nil
}

// CCSID implements ports.Products.
func (r *Db2) CCSID() int { return r.ccsid }

// span opens a span around one datastore call; the returned func ends it.
func span(ctx context.Context, name string) (context.Context, func(error)) {
	ctx, sp := otel.Tracer("nw400r/db2").Start(ctx, name)
	return ctx, func(err error) {
		if err != nil {
			sp.SetStatus(codes.Error, "datastore call failed")
		}
		sp.End()
	}
}

// mapErr turns a db2access failure into a domain error; no cause text reaches the caller.
func mapErr(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s: %w", op, err)
	}
	var dbe *db2access.Error
	switch {
	case errors.Is(err, svcruntime.ErrNotReady):
		return domainerr.Wrap(domainerr.Unavailable, "datastore not connected", err)
	case errors.Is(err, db2access.ErrDataAreaOverflow):
		return domainerr.Wrap(domainerr.FailedPrecondition, "The next product number does not fit the 5 digits of data area NWNXTPRD", err)
	case errors.Is(err, db2access.ErrLimitTooLarge), errors.Is(err, db2access.ErrTooManyRows),
		errors.Is(err, db2access.ErrResultTooLarge), errors.Is(err, db2access.ErrResultMemoryBusy):
		return domainerr.Wrap(domainerr.ResourceExhausted, "The list position is beyond what one read may return", err)
	case errors.As(err, &dbe):
		switch {
		case dbe.SQLState == "23505" || dbe.SQLCode == -803:
			return domainerr.Wrap(domainerr.AlreadyExists, "Product number already exists", err)
		case strings.HasPrefix(dbe.SQLState, "PG"):
			return domainerr.Wrap(domainerr.InvalidArgument, "A value has a character the database CCSID cannot represent", err)
		case dbe.Journal():
			return domainerr.Wrap(domainerr.FailedPrecondition, "PRDMST is not journaled for the configured commit mode", err)
		case dbe.Retryable(), dbe.Unknown:
			return domainerr.Wrap(domainerr.Unavailable, "datastore busy", err)
		}
	}
	return domainerr.Wrap(domainerr.Internal, op, err)
}

func (r *Db2) query(ctx context.Context, op string, sel db2access.Select) ([]db2access.Row, error) {
	ctx, end := span(ctx, op)
	var rows []db2access.Row
	err := r.src.Do(func(s *db2access.Store) error {
		var e error
		rows, e = s.Query(ctx, sel)
		return e
	})
	end(err)
	return rows, mapErr(op, err)
}

func (r *Db2) write(ctx context.Context, op string, st db2access.Stmt) (int64, error) {
	ctx, end := span(ctx, op)
	var n int64
	err := r.src.Do(func(s *db2access.Store) error {
		if r.mode == db2access.CommitNone {
			var e error
			n, e = s.Exec(ctx, st)
			return e
		}
		return s.InTx(ctx, func(tx *db2access.Tx) error {
			var e error
			n, e = tx.Exec(ctx, st)
			return e
		})
	})
	end(err)
	return n, mapErr(op, err)
}

func num(v int64) string { return strconv.FormatInt(v, 10) }

func intOf(row db2access.Row, col string) (int64, error) {
	e, err := row.Exact(col)
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(e.Text, 10, 64)
}

func (r *Db2) decOf(row db2access.Row, col string) (cobolnum.Dec, error) {
	e, err := row.Exact(col)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	d, _, err := r.pricPic.ParseDec(e.Text, cobolnum.Prohibited)
	return d, err
}

// Page implements ports.Products: PRDMSTL1 is the PRDMST data in PMNAME order.
func (r *Db2) Page(ctx context.Context, posKey string, skip, n int) ([]domain.ListRow, error) {
	// PRDMSTL1 has no UNIQUE: equal names come back in arrival order of PRDMST.
	rows, err := r.query(ctx, "db2.page", db2access.Select{
		Table:   r.t.Prdmst,
		Columns: []string{"PMPRD#", "PMNAME", "PMPRIC", "PMSTCK", "PMDISC"},
		Where:   []db2access.Cond{{Column: "PMNAME", Op: db2access.Ge, Value: posKey}},
		OrderBy: []db2access.Order{{Column: "PMNAME"}, db2access.ByArrival},
		Limit:   skip + n,
	})
	if err != nil {
		return nil, err
	}
	if len(rows) <= skip {
		return nil, nil
	}
	rows = rows[skip:]
	out := make([]domain.ListRow, 0, len(rows))
	for _, row := range rows {
		var lr domain.ListRow
		var e1, e2, e3, e4, e5 error
		lr.Prd, e1 = intOf(row, "PMPRD#")
		lr.Name, e2 = row.Text("PMNAME")
		lr.Pric, e3 = r.decOf(row, "PMPRIC")
		lr.Stck, e4 = intOf(row, "PMSTCK")
		lr.Disc, e5 = row.Text("PMDISC")
		if err := errors.Join(e1, e2, e3, e4, e5); err != nil {
			return nil, domainerr.Wrap(domainerr.Internal, "read PRDMST row", err)
		}
		out = append(out, lr)
	}
	return out, nil
}

var prdCols = []string{"PMPRD#", "PMNAME", "PMSUP#", "PMCATG", "PMQPU", "PMPRIC", "PMSTCK", "PMONOR", "PMROLV", "PMDISC"}

// Get implements ports.Products.
func (r *Db2) Get(ctx context.Context, prd int64) (domain.Product, bool, error) {
	rows, err := r.query(ctx, "db2.chain_prdmst", db2access.Select{
		Table: r.t.Prdmst, Columns: prdCols,
		Where: []db2access.Cond{{Column: "PMPRD#", Op: db2access.Eq, Value: num(prd)}},
		Limit: 1,
	})
	if err != nil || len(rows) == 0 {
		return domain.Product{}, false, err
	}
	row := rows[0]
	var p domain.Product
	var errs [10]error
	p.Prd, errs[0] = intOf(row, "PMPRD#")
	p.Name, errs[1] = row.Text("PMNAME")
	p.Sup, errs[2] = intOf(row, "PMSUP#")
	p.Catg, errs[3] = intOf(row, "PMCATG")
	p.Qpu, errs[4] = row.Text("PMQPU")
	p.Pric, errs[5] = r.decOf(row, "PMPRIC")
	p.Stck, errs[6] = intOf(row, "PMSTCK")
	p.Onor, errs[7] = intOf(row, "PMONOR")
	p.Rolv, errs[8] = intOf(row, "PMROLV")
	p.Disc, errs[9] = row.Text("PMDISC")
	if err := errors.Join(errs[:]...); err != nil {
		return domain.Product{}, false, domainerr.Wrap(domainerr.Internal, "read PRDMST row", err)
	}
	return p, true, nil
}

func values(p domain.Product) []db2access.Assign {
	return []db2access.Assign{
		{Column: "PMPRD#", Value: num(p.Prd)},
		{Column: "PMNAME", Value: p.Name},
		{Column: "PMSUP#", Value: num(p.Sup)},
		{Column: "PMCATG", Value: num(p.Catg)},
		{Column: "PMQPU", Value: p.Qpu},
		{Column: "PMPRIC", Value: p.Pric},
		{Column: "PMSTCK", Value: num(p.Stck)},
		{Column: "PMONOR", Value: num(p.Onor)},
		{Column: "PMROLV", Value: num(p.Rolv)},
		{Column: "PMDISC", Value: p.Disc},
	}
}

// imageWhere is the key and every column the screen showed: the optimistic condition.
func imageWhere(p domain.Product) []db2access.Cond {
	vs := values(p)
	out := make([]db2access.Cond, len(vs))
	for i, a := range vs {
		out[i] = db2access.Cond{Column: a.Column, Op: db2access.Eq, Value: a.Value}
	}
	return out
}

// Insert implements ports.Products.
func (r *Db2) Insert(ctx context.Context, p domain.Product) error {
	st, err := r.t.Prdmst.Insert(values(p))
	if err != nil {
		return mapErr("db2.build_insert", err)
	}
	_, err = r.write(ctx, "db2.write_prdmst", st)
	return err
}

// Update implements ports.Products.
func (r *Db2) Update(ctx context.Context, shown, p domain.Product) (bool, error) {
	set := values(p)[1:] // PMPRD# is the key and does not change
	st, err := r.t.Prdmst.Update(set, imageWhere(shown))
	if err != nil {
		return false, mapErr("db2.build_update", err)
	}
	n, err := r.write(ctx, "db2.update_prdmst", st)
	return n > 0, err
}

// Delete implements ports.Products.
func (r *Db2) Delete(ctx context.Context, shown domain.Product) (bool, error) {
	st, err := r.t.Prdmst.Delete(imageWhere(shown))
	if err != nil {
		return false, mapErr("db2.build_delete", err)
	}
	n, err := r.write(ctx, "db2.delete_prdmst", st)
	return n > 0, err
}

// SupplierName implements ports.Products.
func (r *Db2) SupplierName(ctx context.Context, sup int64) (string, bool, error) {
	rows, err := r.query(ctx, "db2.chain_supmst", db2access.Select{
		Table: r.t.Supmst, Columns: []string{"SMNAME"},
		Where: []db2access.Cond{{Column: "SMSUP#", Op: db2access.Eq, Value: num(sup)}},
		Limit: 1,
	})
	if err != nil || len(rows) == 0 {
		return "", false, err
	}
	name, err := rows[0].Text("SMNAME")
	if err != nil {
		return "", false, domainerr.Wrap(domainerr.Internal, "read SUPMST row", err)
	}
	return name, true, nil
}

// CategoryDesc implements ports.Products.
func (r *Db2) CategoryDesc(ctx context.Context, code string) (string, bool, error) {
	rows, err := r.query(ctx, "db2.chain_codtbl", db2access.Select{
		Table: r.t.Codtbl, Columns: []string{"CTDESC"},
		Where: []db2access.Cond{
			{Column: "CTTYPE", Op: db2access.Eq, Value: domain.CategoryType},
			{Column: "CTCODE", Op: db2access.Eq, Value: code},
		},
		Limit: 1,
	})
	if err != nil || len(rows) == 0 {
		return "", false, err
	}
	d, err := rows[0].Text("CTDESC")
	if err != nil {
		return "", false, domainerr.Wrap(domainerr.Internal, "read CODTBL row", err)
	}
	return d, true, nil
}

// Ping implements ports.Products.
func (r *Db2) Ping(ctx context.Context) error {
	_, err := r.query(ctx, "db2.ping", db2access.Select{Table: r.t.Codtbl, Columns: []string{"CTTYPE"}, Limit: 1})
	return err
}

// Peek implements ports.ProductCounter.
func (r *Db2) Peek(ctx context.Context) (int64, error) {
	ctx, end := span(ctx, "db2.read_dtaara")
	var v string
	err := r.src.Do(func(s *db2access.Store) error {
		var e error
		v, e = s.ReadDataArea(ctx, r.area)
		return e
	})
	end(err)
	if err != nil {
		return 0, mapErr("db2.read_dtaara", err)
	}
	n, perr := strconv.ParseInt(v, 10, 64)
	if perr != nil {
		return 0, domainerr.Wrap(domainerr.Internal, "data area value", perr)
	}
	return n, nil
}

// Next implements ports.ProductCounter.
func (r *Db2) Next(ctx context.Context) (int64, error) {
	ctx, end := span(ctx, "db2.increment_dtaara")
	var v string
	err := r.src.Do(func(s *db2access.Store) error {
		var e error
		v, e = s.IncrementDataArea(ctx, r.area, DataAreaWait)
		return e
	})
	end(err)
	if err != nil {
		return 0, mapErr("db2.increment_dtaara", err)
	}
	n, perr := strconv.ParseInt(v, 10, 64)
	if perr != nil {
		return 0, domainerr.Wrap(domainerr.Internal, "data area value", perr)
	}
	return n, nil
}
