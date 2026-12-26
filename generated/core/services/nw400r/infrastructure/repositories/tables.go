// Package repositories implements the ports over Db2 for i through milton_prism/pkg/db2access.
package repositories

import (
	"fmt"

	"milton_prism/pkg/db2access"
)

// Tables are the existing PRDMST, SUPMST and CODTBL tables (DDS physical files).
type Tables struct {
	Prdmst, Supmst, Codtbl db2access.Table
}

type colSpec struct{ name, typ, def string }

func build(schema, name string, key []string, specs []colSpec) (db2access.Table, error) {
	cols := make([]db2access.Column, 0, len(specs))
	for _, s := range specs {
		// A DDS field is NOT NULL WITH DEFAULT (zeros or blanks) unless ALWNULL.
		c, err := db2access.ColumnFromFacts(s.name, s.typ, "NOT_NULL", true, s.def)
		if err != nil {
			return db2access.Table{}, fmt.Errorf("column %s.%s: %w", name, s.name, err)
		}
		cols = append(cols, c)
	}
	t, err := db2access.NewTable(schema, name, cols...)
	if err != nil {
		return db2access.Table{}, err
	}
	return t.WithUniqueKey(key)
}

// NewTables declares the three tables in schema (DB2_LIBRARY).
func NewTables(schema string) (Tables, error) {
	prd, err := build(schema, "PRDMST", []string{"PMPRD#"}, []colSpec{
		{"PMPRD#", "DECIMAL(5, 0)", "ZEROS"},
		{"PMNAME", "CHAR(40)", "BLANKS"},
		{"PMSUP#", "DECIMAL(5, 0)", "ZEROS"},
		{"PMCATG", "NUMERIC(3, 0)", "ZEROS"},
		{"PMQPU", "CHAR(20)", "BLANKS"},
		{"PMPRIC", "DECIMAL(9, 2)", "ZEROS"},
		{"PMSTCK", "DECIMAL(5, 0)", "ZEROS"},
		{"PMONOR", "DECIMAL(5, 0)", "ZEROS"},
		{"PMROLV", "DECIMAL(5, 0)", "ZEROS"},
		{"PMDISC", "CHAR(1)", "BLANKS"},
	})
	if err != nil {
		return Tables{}, err
	}
	sup, err := build(schema, "SUPMST", []string{"SMSUP#"}, []colSpec{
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
	})
	if err != nil {
		return Tables{}, err
	}
	cod, err := build(schema, "CODTBL", []string{"CTTYPE", "CTCODE"}, []colSpec{
		{"CTTYPE", "CHAR(3)", "BLANKS"},
		{"CTCODE", "CHAR(10)", "BLANKS"},
		{"CTDESC", "CHAR(60)", "BLANKS"},
		{"CTALT1", "CHAR(30)", "BLANKS"},
		{"CTALT2", "CHAR(10)", "BLANKS"},
	})
	if err != nil {
		return Tables{}, err
	}
	return Tables{Prdmst: prd, Supmst: sup, Codtbl: cod}, nil
}
