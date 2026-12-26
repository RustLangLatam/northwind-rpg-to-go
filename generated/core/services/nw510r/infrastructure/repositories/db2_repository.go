// Package repositories implements the ports over Db2 for i through
// milton_prism/pkg/db2access, the only way this service reaches the database.
package repositories

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"

	"milton_prism/core/services/nw510r/domain"
	"milton_prism/core/services/nw510r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

// Tables are the three physical files of the program, declared once from the schema
// facts (DDS types after SQL; every DDS field is NOT NULL WITH DEFAULT).
type Tables struct {
	Empmst db2access.Table
	Codtbl db2access.Table
	Empter db2access.Table
}

// NewTables declares the tables in schema (DB2_LIBRARY).
func NewTables(schema string) (Tables, error) {
	table := func(name string, cols [][2]string, unique ...string) (db2access.Table, error) {
		var cs []db2access.Column
		for _, c := range cols {
			col, err := db2access.ParseColumn(c[0], c[1])
			if err != nil {
				return db2access.Table{}, fmt.Errorf("%s.%s: %w", name, c[0], err)
			}
			cs = append(cs, col)
		}
		t, err := db2access.NewTable(schema, name, cs...)
		if err != nil {
			return t, err
		}
		return t.WithUniqueKey(unique)
	}
	var t Tables
	var err error
	if t.Empmst, err = table("EMPMST", [][2]string{
		{"EMEMP#", "DECIMAL(5, 0)"}, {"EMLNAM", "CHAR(20)"}, {"EMFNAM", "CHAR(10)"}, {"EMTITL", "CHAR(30)"},
		{"EMCRTS", "CHAR(25)"}, {"EMBDAT", "DECIMAL(8, 0)"}, {"EMHDAT", "DECIMAL(8, 0)"}, {"EMADDR", "CHAR(60)"},
		{"EMCITY", "CHAR(15)"}, {"EMREGN", "CHAR(15)"}, {"EMPOST", "CHAR(10)"}, {"EMCNTY", "CHAR(15)"},
		{"EMHPHN", "CHAR(24)"}, {"EMEXT", "CHAR(4)"}, {"EMRPTO", "DECIMAL(5, 0)"}, {"EMSTAT", "CHAR(1)"},
	}, "EMEMP#"); err != nil {
		return t, err
	}
	if t.Codtbl, err = table("CODTBL", [][2]string{
		{"CTTYPE", "CHAR(3)"}, {"CTCODE", "CHAR(10)"}, {"CTDESC", "CHAR(60)"}, {"CTALT1", "CHAR(30)"}, {"CTALT2", "CHAR(10)"},
	}, "CTTYPE", "CTCODE"); err != nil {
		return t, err
	}
	t.Empter, err = table("EMPTER", [][2]string{{"ETEMP#", "DECIMAL(5, 0)"}, {"ETTERR", "CHAR(10)"}}, "ETEMP#", "ETTERR")
	return t, err
}

// DB2 is the Db2 adapter.
type DB2 struct {
	store  *svcruntime.Holder[*db2access.Store]
	tables Tables
}

var _ ports.Repository = (*DB2)(nil)

// NewDB2 builds the adapter over a store holder.
func NewDB2(store *svcruntime.Holder[*db2access.Store], tables Tables) *DB2 {
	return &DB2{store: store, tables: tables}
}

var tracer = otel.Tracer("nw510r/db2")

// do runs fn on the connected store inside a span and maps its failure.
func (r *DB2) do(ctx context.Context, op string, fn func(*db2access.Store) error) error {
	_, span := tracer.Start(ctx, "db2."+op)
	defer span.End()
	err := r.store.Do(fn)
	if err != nil {
		span.SetStatus(codes.Error, "db2 call failed")
		err = mapErr(op, err)
	}
	return err
}

// mapErr classifies a database failure for the transport.
func mapErr(op string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s: %w", op, err)
	}
	var dbErr *db2access.Error
	if errors.As(err, &dbErr) {
		switch {
		case dbErr.SQLState == db2access.SQLStateNotRepresentable:
			return domainerr.Wrap(domainerr.InvalidArgument,
				domain.CodeInvalidCode+": a character is not representable in the host CCSID", err)
		case dbErr.SQLState == "23505" || dbErr.SQLCode == -803:
			return domainerr.Wrap(domainerr.AlreadyExists, "the record already exists", err)
		case dbErr.Retryable():
			return domainerr.Wrap(domainerr.Aborted, "the record is locked by another job; retry", err)
		case dbErr.Journal() || dbErr.Unknown:
			return domainerr.Wrap(domainerr.Unavailable, "the database cannot complete the change", err)
		}
		return fmt.Errorf("%s: %w", op, err)
	}
	return fmt.Errorf("%s: %w", op, err)
}

func emp(pemp int32) string { return strconv.Itoa(int(pemp)) }

// EmployeeLastName implements ports.Repository (CHAIN PEMP EMPMST).
func (r *DB2) EmployeeLastName(ctx context.Context, pemp int32) (string, bool, error) {
	var name string
	var found bool
	err := r.do(ctx, "empmst.chain", func(s *db2access.Store) error {
		rows, err := s.Query(ctx, db2access.Select{Table: r.tables.Empmst, Columns: []string{"EMLNAM"},
			Where: []db2access.Cond{{Column: "EMEMP#", Op: db2access.Eq, Value: emp(pemp)}}, Limit: 1})
		if err != nil || len(rows) == 0 {
			return err
		}
		found = true
		name, err = rows[0].Text("EMLNAM")
		return err
	})
	return name, found, err
}

// Territories implements ports.Repository (SETLL/READE LNKKEY EMPTER).
func (r *DB2) Territories(ctx context.Context, pemp int32) ([]string, error) {
	var out []string
	err := r.do(ctx, "empter.reade", func(s *db2access.Store) error {
		rows, err := s.Query(ctx, db2access.Select{Table: r.tables.Empter, Columns: []string{"ETTERR"},
			Where:   []db2access.Cond{{Column: "ETEMP#", Op: db2access.Eq, Value: emp(pemp)}},
			OrderBy: []db2access.Order{{Column: "ETTERR"}}, Limit: domain.SubfileMax})
		if err != nil {
			return err
		}
		for _, row := range rows {
			code, err := row.Text("ETTERR")
			if err != nil {
				return err
			}
			out = append(out, code)
		}
		return nil
	})
	return out, err
}

// CodeDescription implements ports.Repository (CHAIN CTKEY CODTBL).
func (r *DB2) CodeDescription(ctx context.Context, typ, code string) (string, bool, error) {
	var desc string
	var found bool
	err := r.do(ctx, "codtbl.chain", func(s *db2access.Store) error {
		rows, err := s.Query(ctx, db2access.Select{Table: r.tables.Codtbl, Columns: []string{"CTDESC"},
			Where: []db2access.Cond{{Column: "CTTYPE", Op: db2access.Eq, Value: typ},
				{Column: "CTCODE", Op: db2access.Eq, Value: code}}, Limit: 1})
		if err != nil || len(rows) == 0 {
			return err
		}
		found = true
		desc, err = rows[0].Text("CTDESC")
		return err
	})
	return desc, found, err
}

func (r *DB2) keyConds(pemp int32, code string) []db2access.Cond {
	return []db2access.Cond{{Column: "ETEMP#", Op: db2access.Eq, Value: emp(pemp)},
		{Column: "ETTERR", Op: db2access.Eq, Value: code}}
}

// HasTerritory implements ports.Repository (CHAIN LNKKY2 EMPTER).
func (r *DB2) HasTerritory(ctx context.Context, pemp int32, code string) (bool, error) {
	var found bool
	err := r.do(ctx, "empter.chain", func(s *db2access.Store) error {
		rows, err := s.Query(ctx, db2access.Select{Table: r.tables.Empter, Columns: []string{"ETTERR"},
			Where: r.keyConds(pemp, code), Limit: 1})
		found = len(rows) > 0
		return err
	})
	return found, err
}

// AddTerritory implements ports.Repository (WRITE EMPTERR).
func (r *DB2) AddTerritory(ctx context.Context, pemp int32, code string) error {
	return r.do(ctx, "empter.write", func(s *db2access.Store) error {
		return s.InTx(ctx, func(tx *db2access.Tx) error {
			st, err := r.tables.Empter.Insert([]db2access.Assign{
				{Column: "ETEMP#", Value: emp(pemp)}, {Column: "ETTERR", Value: code}})
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, st)
			return err
		})
	})
}

// RemoveTerritory implements ports.Repository (DELETE EMPTERR).
//
// PORT-NOTE: [The record lock of CHAIN is replaced by a keyed DELETE] the RPG program chains
// the record in an update file and deletes it. A stateless call holds no lock across the
// screen; the DELETE names the whole key (EMPTER has no other column, so the key is every
// original value) inside Store.InTx, and 0 rows affected means another job removed it first:
// nothing is written and no message is shown, as the program's N92 does. Verified by the
// repository and handler tests; the 5250 lock wait of a second job is not reproduced.
func (r *DB2) RemoveTerritory(ctx context.Context, pemp int32, code string) (bool, error) {
	var removed bool
	err := r.do(ctx, "empter.delete", func(s *db2access.Store) error {
		return s.InTx(ctx, func(tx *db2access.Tx) error {
			st, err := r.tables.Empter.Delete(r.keyConds(pemp, code))
			if err != nil {
				return err
			}
			n, err := tx.Exec(ctx, st)
			removed = n > 0
			return err
		})
	})
	return removed, err
}

// Ping is the cheap readiness query: one row of EMPTER.
func (r *DB2) Ping(ctx context.Context) error {
	return r.do(ctx, "ping", func(s *db2access.Store) error {
		_, err := s.Query(ctx, db2access.Select{Table: r.tables.Empter, Columns: []string{"ETTERR"}, Limit: 1})
		return err
	})
}
