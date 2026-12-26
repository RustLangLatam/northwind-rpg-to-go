// Package db2 reads the existing CUSMST, ORDHDR, ORDDTL and PRDMST tables and the data
// area NWCOMP through milton_prism/pkg/db2access.
package db2

import (
	"fmt"
	"strings"

	"milton_prism/pkg/db2access"
)

// Tables are the four tables of the existing schema, as the DDS facts declare them.
type Tables struct {
	CUSMST, ORDHDR, ORDDTL, PRDMST db2access.Table
}

type colSpec struct{ name, typ string }

// NewTables declares the tables once. schema "" leaves the names unqualified, so the host
// resolves them in the connection's library (DB2_LIBRARY).
func NewTables(schema string) (Tables, error) {
	build := func(name string, key []string, specs []colSpec) (db2access.Table, error) {
		cols := make([]db2access.Column, 0, len(specs))
		for _, sp := range specs {
			// DDS fields: NOT NULL WITH DEFAULT (blanks or zeros).
			dft := "ZEROS"
			if strings.HasPrefix(sp.typ, "CHAR") {
				dft = "BLANKS"
			}
			c, err := db2access.ColumnFromFacts(sp.name, sp.typ, "NOT_NULL", true, dft)
			if err != nil {
				return db2access.Table{}, fmt.Errorf("column %s.%s: %w", name, sp.name, err)
			}
			cols = append(cols, c)
		}
		t, err := db2access.NewTable(schema, name, cols...)
		if err != nil {
			return db2access.Table{}, err
		}
		return t.WithUniqueKey(key)
	}
	var (
		t   Tables
		err error
	)
	if t.CUSMST, err = build("CUSMST", []string{"CMCUST"}, []colSpec{
		{"CMCUST", "CHAR(5)"}, {"CMNAME", "CHAR(40)"}, {"CMCONT", "CHAR(30)"}, {"CMTITL", "CHAR(30)"},
		{"CMADDR", "CHAR(60)"}, {"CMCITY", "CHAR(15)"}, {"CMREGN", "CHAR(15)"}, {"CMPOST", "CHAR(10)"},
		{"CMCNTY", "CHAR(15)"}, {"CMPHON", "CHAR(24)"}, {"CMFAX", "CHAR(24)"}, {"CMSTAT", "CHAR(1)"},
		{"CMCRDT", "NUMERIC(6, 0)"}, {"CMCHDT", "NUMERIC(6, 0)"}, {"CMCHUS", "CHAR(10)"},
	}); err != nil {
		return Tables{}, err
	}
	if t.ORDDTL, err = build("ORDDTL", []string{"ODORD#", "ODLIN#"}, []colSpec{
		{"ODORD#", "DECIMAL(7, 0)"}, {"ODLIN#", "DECIMAL(3, 0)"}, {"ODPRD#", "DECIMAL(5, 0)"},
		{"ODQTY", "DECIMAL(5, 0)"}, {"ODPRIC", "DECIMAL(9, 2)"}, {"ODDISC", "DECIMAL(3, 2)"},
		{"ODEXT", "DECIMAL(11, 2)"},
	}); err != nil {
		return Tables{}, err
	}
	if t.ORDHDR, err = build("ORDHDR", []string{"OHORD#"}, []colSpec{
		{"OHORD#", "DECIMAL(7, 0)"}, {"OHCUST", "CHAR(5)"}, {"OHEMP#", "DECIMAL(5, 0)"},
		{"OHODAT", "DECIMAL(7, 0)"}, {"OHRDAT", "DECIMAL(7, 0)"}, {"OHSDAT", "DECIMAL(7, 0)"},
		{"OHSHPV", "CHAR(1)"}, {"OHFRT", "DECIMAL(7, 2)"}, {"OHSNAM", "CHAR(40)"}, {"OHSADR", "CHAR(60)"},
		{"OHSCTY", "CHAR(15)"}, {"OHSREG", "CHAR(15)"}, {"OHSPST", "CHAR(10)"}, {"OHSCNT", "CHAR(15)"},
		{"OHTOTL", "DECIMAL(11, 2)"}, {"OHSTAT", "CHAR(1)"}, {"OHENTU", "CHAR(10)"}, {"OHENTD", "NUMERIC(6, 0)"},
	}); err != nil {
		return Tables{}, err
	}
	if t.PRDMST, err = build("PRDMST", []string{"PMPRD#"}, []colSpec{
		{"PMPRD#", "DECIMAL(5, 0)"}, {"PMNAME", "CHAR(40)"}, {"PMSUP#", "DECIMAL(5, 0)"},
		{"PMCATG", "NUMERIC(3, 0)"}, {"PMQPU", "CHAR(20)"}, {"PMPRIC", "DECIMAL(9, 2)"},
		{"PMSTCK", "DECIMAL(5, 0)"}, {"PMONOR", "DECIMAL(5, 0)"}, {"PMROLV", "DECIMAL(5, 0)"},
		{"PMDISC", "CHAR(1)"},
	}); err != nil {
		return Tables{}, err
	}
	return t, nil
}
