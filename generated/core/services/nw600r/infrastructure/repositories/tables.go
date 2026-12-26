package repositories

import (
	"fmt"
	"strings"

	"milton_prism/pkg/db2access"
)

// Tables are the tables of the existing schema this service uses, declared once with the
// types of the schema facts, verbatim.
type Tables struct {
	Codtbl, Cusmst, Empmst, Orddtl, Ordhdr, Prdmst db2access.Table
}

type colDef struct{ name, typ string }

func table(schema, name string, key []string, defs []colDef) (db2access.Table, error) {
	cols := make([]db2access.Column, 0, len(defs))
	for _, d := range defs {
		dflt := "ZEROS"
		if strings.HasPrefix(d.typ, "CHAR") {
			dflt = "BLANKS"
		}
		// DDS fields without ALWNULL: NOT NULL WITH DEFAULT (blanks or zeros, no DFT).
		c, err := db2access.ColumnFromFacts(d.name, d.typ, "NOT_NULL", true, dflt)
		if err != nil {
			return db2access.Table{}, fmt.Errorf("%s.%s: %w", name, d.name, err)
		}
		cols = append(cols, c)
	}
	t, err := db2access.NewTable(schema, name, cols...)
	if err != nil {
		return db2access.Table{}, err
	}
	return t.WithUniqueKey(key)
}

// NewTables declares the tables in schema (DB2_LIBRARY; empty for the job's library list).
func NewTables(schema string) (Tables, error) {
	var t Tables
	var err error
	if t.Codtbl, err = table(schema, "CODTBL", []string{"CTTYPE", "CTCODE"}, []colDef{
		{"CTTYPE", "CHAR(3)"}, {"CTCODE", "CHAR(10)"}, {"CTDESC", "CHAR(60)"}, {"CTALT1", "CHAR(30)"}, {"CTALT2", "CHAR(10)"},
	}); err != nil {
		return Tables{}, err
	}
	if t.Cusmst, err = table(schema, "CUSMST", []string{"CMCUST"}, []colDef{
		{"CMCUST", "CHAR(5)"}, {"CMNAME", "CHAR(40)"}, {"CMCONT", "CHAR(30)"}, {"CMTITL", "CHAR(30)"},
		{"CMADDR", "CHAR(60)"}, {"CMCITY", "CHAR(15)"}, {"CMREGN", "CHAR(15)"}, {"CMPOST", "CHAR(10)"},
		{"CMCNTY", "CHAR(15)"}, {"CMPHON", "CHAR(24)"}, {"CMFAX", "CHAR(24)"}, {"CMSTAT", "CHAR(1)"},
		{"CMCRDT", "NUMERIC(6, 0)"}, {"CMCHDT", "NUMERIC(6, 0)"}, {"CMCHUS", "CHAR(10)"},
	}); err != nil {
		return Tables{}, err
	}
	if t.Empmst, err = table(schema, "EMPMST", []string{"EMEMP#"}, []colDef{
		{"EMEMP#", "DECIMAL(5, 0)"}, {"EMLNAM", "CHAR(20)"}, {"EMFNAM", "CHAR(10)"}, {"EMTITL", "CHAR(30)"},
		{"EMCRTS", "CHAR(25)"}, {"EMBDAT", "DECIMAL(8, 0)"}, {"EMHDAT", "DECIMAL(8, 0)"}, {"EMADDR", "CHAR(60)"},
		{"EMCITY", "CHAR(15)"}, {"EMREGN", "CHAR(15)"}, {"EMPOST", "CHAR(10)"}, {"EMCNTY", "CHAR(15)"},
		{"EMHPHN", "CHAR(24)"}, {"EMEXT", "CHAR(4)"}, {"EMRPTO", "DECIMAL(5, 0)"}, {"EMSTAT", "CHAR(1)"},
	}); err != nil {
		return Tables{}, err
	}
	if t.Orddtl, err = table(schema, "ORDDTL", []string{"ODORD#", "ODLIN#"}, []colDef{
		{"ODORD#", "DECIMAL(7, 0)"}, {"ODLIN#", "DECIMAL(3, 0)"}, {"ODPRD#", "DECIMAL(5, 0)"}, {"ODQTY", "DECIMAL(5, 0)"},
		{"ODPRIC", "DECIMAL(9, 2)"}, {"ODDISC", "DECIMAL(3, 2)"}, {"ODEXT", "DECIMAL(11, 2)"},
	}); err != nil {
		return Tables{}, err
	}
	if t.Ordhdr, err = table(schema, "ORDHDR", []string{"OHORD#"}, []colDef{
		{"OHORD#", "DECIMAL(7, 0)"}, {"OHCUST", "CHAR(5)"}, {"OHEMP#", "DECIMAL(5, 0)"}, {"OHODAT", "DECIMAL(7, 0)"},
		{"OHRDAT", "DECIMAL(7, 0)"}, {"OHSDAT", "DECIMAL(7, 0)"}, {"OHSHPV", "CHAR(1)"}, {"OHFRT", "DECIMAL(7, 2)"},
		{"OHSNAM", "CHAR(40)"}, {"OHSADR", "CHAR(60)"}, {"OHSCTY", "CHAR(15)"}, {"OHSREG", "CHAR(15)"},
		{"OHSPST", "CHAR(10)"}, {"OHSCNT", "CHAR(15)"}, {"OHTOTL", "DECIMAL(11, 2)"}, {"OHSTAT", "CHAR(1)"},
		{"OHENTU", "CHAR(10)"}, {"OHENTD", "NUMERIC(6, 0)"},
	}); err != nil {
		return Tables{}, err
	}
	if t.Prdmst, err = table(schema, "PRDMST", []string{"PMPRD#"}, []colDef{
		{"PMPRD#", "DECIMAL(5, 0)"}, {"PMNAME", "CHAR(40)"}, {"PMSUP#", "DECIMAL(5, 0)"}, {"PMCATG", "NUMERIC(3, 0)"},
		{"PMQPU", "CHAR(20)"}, {"PMPRIC", "DECIMAL(9, 2)"}, {"PMSTCK", "DECIMAL(5, 0)"}, {"PMONOR", "DECIMAL(5, 0)"},
		{"PMROLV", "DECIMAL(5, 0)"}, {"PMDISC", "CHAR(1)"},
	}); err != nil {
		return Tables{}, err
	}
	return t, nil
}

// All lists every table, for a test to declare on the fake.
func (t Tables) All() []db2access.Table {
	return []db2access.Table{t.Codtbl, t.Cusmst, t.Empmst, t.Orddtl, t.Ordhdr, t.Prdmst}
}

// Written lists the tables this service changes: Open checks they are journaled under
// commitment control.
func (t Tables) Written() []db2access.Table {
	return []db2access.Table{t.Ordhdr, t.Orddtl, t.Prdmst}
}
