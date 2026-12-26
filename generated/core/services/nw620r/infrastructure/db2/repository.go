package db2

import (
	"context"
	"errors"
	"fmt"

	cobolnum "github.com/RustLangLatam/cobolnum-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"milton_prism/core/services/nw620r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/rpgops"
)

// Data area NWCOMP: the company name printed on every page (*CHAR 40).
const (
	CompanyArea    = "NWCOMP"
	CompanyLength  = 40
	DefaultAreaLib = "NWLEGDTA"
)

// Repository implements the read ports over a db2access store held by a Holder.
type Repository struct {
	store  *svcruntime.Holder[*db2access.Store]
	tables Tables
	area   db2access.CharDataArea
	tracer trace.Tracer
}

// NewRepository builds the repository. areaLibrary is the library of the NWCOMP data area
// (DATA_AREA_LIBRARY_NWCOMP).
func NewRepository(store *svcruntime.Holder[*db2access.Store], tables Tables, areaLibrary string) *Repository {
	return &Repository{
		store:  store,
		tables: tables,
		area:   db2access.CharDataArea{Library: areaLibrary, Name: CompanyArea, Length: CompanyLength},
		tracer: otel.Tracer("nw620r/db2"),
	}
}

// query runs one read under a span.
func (r *Repository) query(ctx context.Context, table db2access.Table, sel db2access.Select) ([]db2access.Row, error) {
	ctx, span := r.tracer.Start(ctx, "db2.select "+table.Name(), trace.WithAttributes(attribute.String("db.sql.table", table.Name())))
	defer span.End()
	var rows []db2access.Row
	err := r.store.Do(func(st *db2access.Store) error {
		var qerr error
		rows, qerr = st.Query(ctx, sel)
		return qerr
	})
	if err != nil {
		span.SetStatus(codes.Error, "query failed")
		return nil, mapError(err)
	}
	return rows, nil
}

// mapError classifies a store failure for the transport: a character the CCSID cannot
// represent is an invalid argument, a notReady or lock timeout is unavailable.
func mapError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var dbErr *db2access.Error
	if errors.As(err, &dbErr) && dbErr.SQLState == db2access.SQLStateNotRepresentable {
		return domainerr.Wrap(domainerr.InvalidArgument, domain.CodeStoreFailure+" Failure_Text_Not_Representable", err)
	}
	return domainerr.Wrap(domainerr.Unavailable, domain.CodeStoreFailure+" Failure_Store_Unavailable", err)
}

func text(row db2access.Row, name string, length int) (rpgops.Char, error) {
	s, err := row.Text(name)
	if err != nil {
		return rpgops.Char{}, err
	}
	return rpgops.NewChar(length, s)
}

func dec(row db2access.Row, name string) (cobolnum.Dec, error) {
	e, err := row.Exact(name)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	if !e.HasDec {
		return cobolnum.Dec{}, fmt.Errorf("column %s: no cobolnum value", name)
	}
	return e.Dec, nil
}

// CompanyName is IN COMPNM.
func (r *Repository) CompanyName(ctx context.Context) (rpgops.Char, error) {
	ctx, span := r.tracer.Start(ctx, "db2.read data area "+CompanyArea)
	defer span.End()
	var v string
	err := r.store.Do(func(st *db2access.Store) error {
		var rerr error
		v, rerr = st.ReadCharDataArea(ctx, r.area)
		return rerr
	})
	if err != nil {
		span.SetStatus(codes.Error, "read failed")
		if errors.Is(err, db2access.ErrDataAreaShape) {
			// RPG status 00411: IN into a field of another length stops the program.
			err = fmt.Errorf("%w: %w", rpgops.ErrDataAreaLength, err)
		}
		return rpgops.Char{}, mapError(err)
	}
	c, err := rpgops.NewChar(CompanyLength, v)
	if err != nil {
		return rpgops.Char{}, domain.ErrData(err)
	}
	return c, nil
}

// Header is CHAIN ORDHDR.
func (r *Repository) Header(ctx context.Context, order cobolnum.Dec) (domain.OrderHeader, bool, error) {
	rows, err := r.query(ctx, r.tables.ORDHDR, db2access.Select{
		Table:   r.tables.ORDHDR,
		Columns: []string{"OHORD#", "OHCUST", "OHODAT", "OHFRT", "OHSNAM", "OHSADR", "OHSCTY", "OHSPST", "OHSCNT"},
		Where:   []db2access.Cond{{Column: "OHORD#", Op: db2access.Eq, Value: order.Plain()}},
		OrderBy: []db2access.Order{{Column: "OHORD#"}},
		Limit:   1, // OHORD# is a unique key
	})
	if err != nil {
		return domain.OrderHeader{}, false, err
	}
	if len(rows) == 0 {
		return domain.OrderHeader{}, false, nil
	}
	row := rows[0]
	var h domain.OrderHeader
	if h.Order, err = dec(row, "OHORD#"); err != nil {
		return domain.OrderHeader{}, false, domain.ErrData(err)
	}
	if h.OrderDate, err = dec(row, "OHODAT"); err != nil {
		return domain.OrderHeader{}, false, domain.ErrData(err)
	}
	if h.Freight, err = dec(row, "OHFRT"); err != nil {
		return domain.OrderHeader{}, false, domain.ErrData(err)
	}
	for _, f := range []struct {
		dst  *rpgops.Char
		name string
		n    int
	}{
		{&h.Customer, "OHCUST", domain.CustomerLen}, {&h.ShipName, "OHSNAM", domain.ShipNameLen},
		{&h.ShipAddress, "OHSADR", domain.ShipAddrLen}, {&h.ShipCity, "OHSCTY", domain.ShipCityLen},
		{&h.ShipPostal, "OHSPST", domain.ShipPostalLen}, {&h.ShipCountry, "OHSCNT", domain.ShipCountryLen},
	} {
		if *f.dst, err = text(row, f.name, f.n); err != nil {
			return domain.OrderHeader{}, false, domain.ErrData(err)
		}
	}
	return h, true, nil
}

// Lines is SETLL / READE ORDDTL on the order, in ODLIN# order.
func (r *Repository) Lines(ctx context.Context, order cobolnum.Dec) ([]domain.OrderLine, error) {
	rows, err := r.query(ctx, r.tables.ORDDTL, db2access.Select{
		Table:   r.tables.ORDDTL,
		Columns: []string{"ODLIN#", "ODPRD#", "ODQTY", "ODPRIC", "ODDISC"},
		Where: []db2access.Cond{
			{Column: "ODORD#", Op: db2access.Eq, Value: order.Plain()},
			{Column: "ODLIN#", Op: db2access.Ge, Value: "0"},
		},
		OrderBy: []db2access.Order{{Column: "ODLIN#"}},
		Limit:   domain.MaxLines, // ODLIN# 3,0 from 0: at most 1000 lines
	})
	if err != nil {
		return nil, err
	}
	lines := make([]domain.OrderLine, 0, len(rows))
	for _, row := range rows {
		var ln domain.OrderLine
		for _, f := range []struct {
			dst  *cobolnum.Dec
			name string
		}{{&ln.Line, "ODLIN#"}, {&ln.Product, "ODPRD#"}, {&ln.Quantity, "ODQTY"}, {&ln.Price, "ODPRIC"}, {&ln.Discount, "ODDISC"}} {
			if *f.dst, err = dec(row, f.name); err != nil {
				return nil, domain.ErrData(err)
			}
		}
		lines = append(lines, ln)
	}
	return lines, nil
}

// CustomerName is CHAIN CUSMST, returning CMNAME.
func (r *Repository) CustomerName(ctx context.Context, customer rpgops.Char) (rpgops.Char, bool, error) {
	rows, err := r.query(ctx, r.tables.CUSMST, db2access.Select{
		Table:   r.tables.CUSMST,
		Columns: []string{"CMCUST", "CMNAME"},
		Where:   []db2access.Cond{{Column: "CMCUST", Op: db2access.Eq, Value: customer.String()}},
		OrderBy: []db2access.Order{{Column: "CMCUST"}},
		Limit:   1, // CMCUST is a unique key
	})
	if err != nil || len(rows) == 0 {
		return rpgops.Char{}, false, err
	}
	name, err := text(rows[0], "CMNAME", domain.CustomerNameLn)
	if err != nil {
		return rpgops.Char{}, false, domain.ErrData(err)
	}
	return name, true, nil
}

// ProductName is CHAIN PRDMST, returning PMNAME.
func (r *Repository) ProductName(ctx context.Context, product cobolnum.Dec) (rpgops.Char, bool, error) {
	rows, err := r.query(ctx, r.tables.PRDMST, db2access.Select{
		Table:   r.tables.PRDMST,
		Columns: []string{"PMPRD#", "PMNAME"},
		Where:   []db2access.Cond{{Column: "PMPRD#", Op: db2access.Eq, Value: product.Plain()}},
		OrderBy: []db2access.Order{{Column: "PMPRD#"}},
		Limit:   1, // PMPRD# is a unique key
	})
	if err != nil || len(rows) == 0 {
		return rpgops.Char{}, false, err
	}
	name, err := text(rows[0], "PMNAME", domain.ProductNameLen)
	if err != nil {
		return rpgops.Char{}, false, domain.ErrData(err)
	}
	return name, true, nil
}

// Ping is the readiness probe: the connection is up and the host answers a one-row read.
func (r *Repository) Ping(ctx context.Context) error {
	if err := r.store.Ready(ctx); err != nil {
		return err
	}
	_, err := r.query(ctx, r.tables.CUSMST, db2access.Select{
		Table:   r.tables.CUSMST,
		Columns: []string{"CMCUST"},
		OrderBy: []db2access.Order{{Column: "CMCUST"}},
		Limit:   1,
	})
	return err
}
