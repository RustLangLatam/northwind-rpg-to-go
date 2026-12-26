package repositories

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw600r/domain"
	"milton_prism/core/services/nw600r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

// StoreHolder is the connection holder: svcruntime.Holder[*db2access.Store] satisfies it.
type StoreHolder interface {
	Do(fn func(*db2access.Store) error) error
}

var _ StoreHolder = (*svcruntime.Holder[*db2access.Store])(nil)

// Libraries are the libraries of the data areas (DATA_AREA_LIBRARY_<NAME>).
type Libraries struct {
	OrderNumber string // NWNXTORD
	Company     string // NWCOMP
}

const (
	dataAreaWait = 5 * time.Second
	// ODLIN# is 3P 0: at most 1000 lines (0 to 999) belong to one order.
	maxLines = 1000
)

// Repository is the Db2 adapter of ports.Repository over milton_prism/pkg/db2access.
type Repository struct {
	store  StoreHolder
	tables Tables
	mode   db2access.CommitMode
	libs   Libraries
}

var _ ports.Repository = (*Repository)(nil)

// New builds the repository; mode is DB2_COMMIT_MODE, which decides how writes run.
func New(store StoreHolder, tables Tables, mode db2access.CommitMode, libs Libraries) *Repository {
	return &Repository{store: store, tables: tables, mode: mode, libs: libs}
}

var tracer = otel.Tracer("nw600r/db2")

// span opens the span of one datastore call.
func span(ctx context.Context, op, table string) (context.Context, func(error)) {
	ctx, sp := tracer.Start(ctx, op)
	sp.SetAttributes(attribute.String("db.system", "db2"), attribute.String("db.sql.table", table))
	return ctx, func(err error) {
		if err != nil {
			sp.SetStatus(codes.Error, "datastore call failed")
		}
		sp.End()
	}
}

// mapErr turns a store failure into the domain's classified errors; the cause stays in
// the chain, never in the message.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var dbErr *db2access.Error
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, svcruntime.ErrNotReady):
		return err
	case errors.Is(err, db2access.ErrDataAreaOverflow):
		return domain.OrderNumberExhausted()
	case errors.As(err, &dbErr):
		switch {
		case dbErr.SQLState == db2access.SQLStateNotRepresentable:
			return domain.TextNotSingleByte("a character is not representable in the file's CCSID")
		case dbErr.SQLState == "23505" || dbErr.SQLCode == -803:
			return domain.Duplicate()
		case dbErr.Retryable():
			return domainerr.Wrap(domainerr.Aborted, domain.ErrCodeRecordLocked+" Failure_Record_Locked: a record is locked by another job; retry", err)
		}
		return domain.Unavailable(err)
	}
	var de *domainerr.Error
	if errors.As(err, &de) {
		return err
	}
	return domain.Internal(err)
}

type queryFn func(context.Context, db2access.Select) ([]db2access.Row, error)

func trim(s string) string { return strings.TrimRight(s, " ") }

func (r *Repository) read(ctx context.Context, t db2access.Table, op string, sel db2access.Select, fn func([]db2access.Row) error) error {
	ctx, end := span(ctx, op, t.Name())
	err := r.store.Do(func(s *db2access.Store) error {
		rows, err := s.Query(ctx, sel)
		if err != nil {
			return err
		}
		return fn(rows)
	})
	end(err)
	return mapErr(err)
}

func eq(col string, v any) db2access.Cond {
	return db2access.Cond{Column: col, Op: db2access.Eq, Value: v}
}

// Customer is CHAIN CUSMSTR.
func (r *Repository) Customer(ctx context.Context, key string) (domain.Customer, bool, error) {
	var out domain.Customer
	found := false
	err := r.read(ctx, r.tables.Cusmst, "db2.chain.CUSMST", db2access.Select{
		Table:   r.tables.Cusmst,
		Columns: []string{"CMNAME", "CMADDR", "CMCITY", "CMREGN", "CMPOST", "CMCNTY"},
		Where:   []db2access.Cond{eq("CMCUST", key)},
		Limit:   1,
	}, func(rows []db2access.Row) error {
		if len(rows) == 0 {
			return nil
		}
		found = true
		for _, f := range []struct {
			col string
			dst *string
		}{{"CMNAME", &out.Name}, {"CMADDR", &out.Address}, {"CMCITY", &out.City}, {"CMREGN", &out.Region},
			{"CMPOST", &out.Postal}, {"CMCNTY", &out.Country}} {
			v, err := rows[0].Text(f.col)
			if err != nil {
				return err
			}
			*f.dst = trim(v)
		}
		return nil
	})
	return out, found, err
}

// Employee is CHAIN EMPMSTR.
func (r *Repository) Employee(ctx context.Context, number domain.Dec) (domain.Employee, bool, error) {
	var out domain.Employee
	found := false
	err := r.read(ctx, r.tables.Empmst, "db2.chain.EMPMST", db2access.Select{
		Table:   r.tables.Empmst,
		Columns: []string{"EMFNAM", "EMLNAM"},
		Where:   []db2access.Cond{eq("EMEMP#", number.Plain())},
		Limit:   1,
	}, func(rows []db2access.Row) error {
		if len(rows) == 0 {
			return nil
		}
		found = true
		f, err := rows[0].Text("EMFNAM")
		if err != nil {
			return err
		}
		l, err := rows[0].Text("EMLNAM")
		if err != nil {
			return err
		}
		out = domain.Employee{First: trim(f), Last: trim(l)}
		return nil
	})
	return out, found, err
}

// ShipVia is CHAIN CODTBLR with the key ('SHP', code).
func (r *Repository) ShipVia(ctx context.Context, code string) (string, bool, error) {
	var desc string
	found := false
	err := r.read(ctx, r.tables.Codtbl, "db2.chain.CODTBL", db2access.Select{
		Table:   r.tables.Codtbl,
		Columns: []string{"CTDESC"},
		Where:   []db2access.Cond{eq("CTTYPE", "SHP"), eq("CTCODE", code)},
		Limit:   1,
	}, func(rows []db2access.Row) error {
		if len(rows) == 0 {
			return nil
		}
		found = true
		v, err := rows[0].Text("CTDESC")
		desc = trim(v)
		return err
	})
	return desc, found, err
}

func productFrom(rows []db2access.Row) (domain.Product, bool, error) {
	if len(rows) == 0 {
		return domain.Product{}, false, nil
	}
	n, err := rows[0].Text("PMNAME")
	if err != nil {
		return domain.Product{}, false, err
	}
	price, err := rows[0].Exact("PMPRIC")
	if err != nil {
		return domain.Product{}, false, err
	}
	stock, err := rows[0].Exact("PMSTCK")
	if err != nil {
		return domain.Product{}, false, err
	}
	return domain.Product{Name: trim(n), Price: price.Dec, Stock: stock.Dec}, true, nil
}

func (r *Repository) productSelect(number domain.Dec) db2access.Select {
	return db2access.Select{
		Table:   r.tables.Prdmst,
		Columns: []string{"PMNAME", "PMPRIC", "PMSTCK"},
		Where:   []db2access.Cond{eq("PMPRD#", number.Plain())},
		Limit:   1,
	}
}

// Product is CHAIN PRDMSTR.
func (r *Repository) Product(ctx context.Context, number domain.Dec) (domain.Product, bool, error) {
	var p domain.Product
	found := false
	err := r.read(ctx, r.tables.Prdmst, "db2.chain.PRDMST", r.productSelect(number), func(rows []db2access.Row) error {
		var err error
		p, found, err = productFrom(rows)
		return err
	})
	return p, found, err
}

// NextOrder is the IN *LOCK, ADD 1 and OUT of the NWNXTORD data area in one call.
//
// PORT-GAP: [A full order number data area is refused instead of wrapping to zero] RPG ADD 1
// to NXTORD 9999999 stores 0000000 without any status and OUT writes it; the port refuses
// the increment (db2access.ErrDataAreaOverflow, FailedPrecondition) and writes nothing, so
// the numbers after 9999999 that the original would reuse are never issued.
//
// It runs outside any unit of work: data areas are not under commitment control.
func (r *Repository) NextOrder(ctx context.Context) (domain.Dec, error) {
	ctx, end := span(ctx, "db2.dataarea.NWNXTORD", "NWNXTORD")
	var text string
	err := r.store.Do(func(s *db2access.Store) error {
		var err error
		text, err = s.IncrementDataArea(ctx, db2access.DataArea{Library: r.libs.OrderNumber, Name: "NWNXTORD", Digits: 7, Scale: 0}, dataAreaWait)
		return err
	})
	end(err)
	if err != nil {
		return domain.Dec{}, mapErr(err)
	}
	var c domain.Calc
	d := c.Dec(domain.PicOrd, text)
	if c.Err != nil {
		return domain.Dec{}, domain.Internal(c.Err)
	}
	return d, nil
}

// Write runs fn in a unit of work (InTx) under any commit mode but *NONE, and as single
// statements under *NONE.
func (r *Repository) Write(ctx context.Context, fn func(ports.UnitOfWork) error) error {
	ctx, end := span(ctx, "db2.write.order", "ORDHDR")
	err := r.store.Do(func(s *db2access.Store) error {
		if r.mode.Transactional() {
			return s.InTx(ctx, func(tx *db2access.Tx) error {
				return fn(&unit{r: r, query: tx.Query, exec: tx.Exec})
			})
		}
		return fn(&unit{r: r, query: s.Query, exec: s.Exec})
	})
	end(err)
	return mapErr(err)
}

type unit struct {
	r     *Repository
	query queryFn
	exec  func(context.Context, db2access.Stmt) (int64, error)
}

var _ ports.UnitOfWork = (*unit)(nil)

func set(col string, v any) db2access.Assign { return db2access.Assign{Column: col, Value: v} }

func (u *unit) insert(ctx context.Context, t db2access.Table, op string, set []db2access.Assign) error {
	st, err := t.Insert(set)
	if err != nil {
		return err
	}
	ctx, end := span(ctx, op, t.Name())
	_, err = u.exec(ctx, st)
	end(err)
	return err
}

// InsertHeader is WRITE ORDHDRR.
func (u *unit) InsertHeader(ctx context.Context, h domain.OrderHeader) error {
	return u.insert(ctx, u.r.tables.Ordhdr, "db2.write.ORDHDR", []db2access.Assign{
		set("OHORD#", h.Order.Plain()), set("OHCUST", h.Customer), set("OHEMP#", h.Employee.Plain()),
		set("OHODAT", h.OrderDate.Plain()), set("OHRDAT", h.RequiredDate.Plain()), set("OHSDAT", h.ShippedDate.Plain()),
		set("OHSHPV", h.ShipVia), set("OHFRT", h.Freight.Plain()), set("OHSNAM", h.ShipName),
		set("OHSADR", h.ShipAddress), set("OHSCTY", h.ShipCity), set("OHSREG", h.ShipRegion),
		set("OHSPST", h.ShipPostal), set("OHSCNT", h.ShipCountry), set("OHTOTL", h.Total.Plain()),
		set("OHSTAT", h.Status), set("OHENTU", h.EnteredBy), set("OHENTD", h.EnteredDate.Plain()),
	})
}

// InsertLine is WRITE ORDDTLR.
func (u *unit) InsertLine(ctx context.Context, l domain.OrderLine) error {
	return u.insert(ctx, u.r.tables.Orddtl, "db2.write.ORDDTL", []db2access.Assign{
		set("ODORD#", l.Order.Plain()), set("ODLIN#", l.Line.Plain()), set("ODPRD#", l.Product.Plain()),
		set("ODQTY", l.Quantity.Plain()), set("ODPRIC", l.Price.Plain()), set("ODDISC", l.Discount.Plain()),
		set("ODEXT", l.Extended.Plain()),
	})
}

// Product is CHAIN PRDMSTR inside the unit of work.
func (u *unit) Product(ctx context.Context, number domain.Dec) (domain.Product, bool, error) {
	ctx, end := span(ctx, "db2.chain.PRDMST", u.r.tables.Prdmst.Name())
	rows, err := u.query(ctx, u.r.productSelect(number))
	end(err)
	if err != nil {
		return domain.Product{}, false, err
	}
	return productFrom(rows)
}

// UpdateStock is UPDATE PRDMSTR. The WHERE holds the key and the PMSTCK the unit of work
// read, so a record another job changed in between is not overwritten.
func (u *unit) UpdateStock(ctx context.Context, number, old, stock domain.Dec) (bool, error) {
	st, err := u.r.tables.Prdmst.Update(
		[]db2access.Assign{set("PMSTCK", stock.Plain())},
		[]db2access.Cond{eq("PMPRD#", number.Plain()), eq("PMSTCK", old.Plain())})
	if err != nil {
		return false, err
	}
	ctx, end := span(ctx, "db2.update.PRDMST", u.r.tables.Prdmst.Name())
	n, err := u.exec(ctx, st)
	end(err)
	return n == 1, err
}

// Invoice reads what NW620R reads: ORDHDR, CUSMST, ORDDTL, PRDMST and the NWCOMP data
// area.
func (r *Repository) Invoice(ctx context.Context, order domain.Dec) (domain.InvoiceData, bool, error) {
	var d domain.InvoiceData
	found := false
	err := r.read(ctx, r.tables.Ordhdr, "db2.chain.ORDHDR", db2access.Select{
		Table:   r.tables.Ordhdr,
		Columns: []string{"OHORD#", "OHCUST", "OHODAT", "OHFRT", "OHSNAM", "OHSADR", "OHSCTY", "OHSPST", "OHSCNT"},
		Where:   []db2access.Cond{eq("OHORD#", order.Plain())},
		Limit:   1,
	}, func(rows []db2access.Row) error {
		if len(rows) == 0 {
			return nil
		}
		found = true
		row := rows[0]
		num := func(col string) (domain.Dec, error) {
			e, err := row.Exact(col)
			return e.Dec, err
		}
		var err error
		if d.Header.Order, err = num("OHORD#"); err != nil {
			return err
		}
		if d.Header.OrderDate, err = num("OHODAT"); err != nil {
			return err
		}
		if d.Header.Freight, err = num("OHFRT"); err != nil {
			return err
		}
		for _, f := range []struct {
			col string
			dst *string
		}{{"OHCUST", &d.Header.Customer}, {"OHSNAM", &d.Header.ShipName}, {"OHSADR", &d.Header.ShipAddress},
			{"OHSCTY", &d.Header.ShipCity}, {"OHSPST", &d.Header.ShipPostal}, {"OHSCNT", &d.Header.ShipCountry}} {
			v, err := row.Text(f.col)
			if err != nil {
				return err
			}
			*f.dst = trim(v)
		}
		return nil
	})
	if err != nil || !found {
		return domain.InvoiceData{}, false, err
	}

	cust, ok, err := r.Customer(ctx, d.Header.Customer)
	if err != nil {
		return domain.InvoiceData{}, false, err
	}
	if ok {
		d.CustomerName = cust.Name
	}

	err = r.read(ctx, r.tables.Orddtl, "db2.range.ORDDTL", db2access.Select{
		Table:   r.tables.Orddtl,
		Where:   []db2access.Cond{eq("ODORD#", order.Plain()), {Column: "ODLIN#", Op: db2access.Ge, Value: "0"}},
		OrderBy: []db2access.Order{{Column: "ODLIN#"}},
		Limit:   maxLines,
	}, func(rows []db2access.Row) error {
		for _, row := range rows {
			var l domain.InvoiceLine
			for _, f := range []struct {
				col string
				dst *domain.Dec
			}{{"ODLIN#", &l.Line}, {"ODPRD#", &l.Product}, {"ODQTY", &l.Quantity}, {"ODPRIC", &l.Price}, {"ODDISC", &l.Discount}} {
				e, err := row.Exact(f.col)
				if err != nil {
					return err
				}
				*f.dst = e.Dec
			}
			d.Lines = append(d.Lines, l)
		}
		return nil
	})
	if err != nil {
		return domain.InvoiceData{}, false, err
	}

	names := map[string]string{} // one PRDMST read per distinct product
	for i := range d.Lines {
		k := d.Lines[i].Product.Plain()
		name, seen := names[k]
		if !seen {
			p, ok, err := r.Product(ctx, d.Lines[i].Product)
			if err != nil {
				return domain.InvoiceData{}, false, err
			}
			if ok {
				name = p.Name
			}
			names[k] = name
		}
		d.Lines[i].ProductName = name
	}

	ctx, end := span(ctx, "db2.dataarea.NWCOMP", "NWCOMP")
	err = r.store.Do(func(s *db2access.Store) error {
		v, err := s.ReadCharDataArea(ctx, db2access.CharDataArea{Library: r.libs.Company, Name: "NWCOMP", Length: 40})
		d.Company = trim(v)
		return err
	})
	end(err)
	if err != nil {
		return domain.InvoiceData{}, false, mapErr(err)
	}
	return d, true, nil
}
