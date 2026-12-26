package nw610r_test

import (
	"context"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/pkg/db2access"
)

func mustOrd(t *testing.T, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := domain.PicOrd.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// deletePaged is a DELETE of the PAGED customer's orders, run like another job would.
func (e *env) deletePaged() {
	e.t.Helper()
	st, err := e.tables.Ordhdr.Delete([]db2access.Cond{{Column: "OHCUST", Op: db2access.Eq, Value: "PAGED"}})
	if err != nil {
		e.t.Fatal(err)
	}
	err = e.holder.Do(func(s *db2access.Store) error {
		_, err := s.Exec(context.Background(), st)
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

// run executes a write the way another job would, under the commit mode.
func (e *env) run(st db2access.Stmt, mode string) error {
	return e.holder.Do(func(s *db2access.Store) error {
		if mode == "*NONE" {
			_, err := s.Exec(context.Background(), st)
			return err
		}
		return s.InTx(context.Background(), func(tx *db2access.Tx) error {
			_, err := tx.Exec(context.Background(), st)
			return err
		})
	})
}
