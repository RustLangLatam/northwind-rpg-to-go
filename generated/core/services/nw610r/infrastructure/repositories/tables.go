package repositories

import (
	"fmt"

	"milton_prism/pkg/db2access"
)

// The tables below are the customer's EXISTING Db2 tables (facts read from the DDS).
// Every DDS field is NOT NULL WITH DEFAULT (blanks or zeros).

type tableSpec struct {
	name   string
	cols   [][2]string
	unique []string
}

func (t tableSpec) build(schema string) (db2access.Table, error) {
	cols := make([]db2access.Column, 0, len(t.cols))
	for _, c := range t.cols {
		col, err := db2access.ColumnFromFacts(c[0], c[1], "NOT_NULL", true, "")
		if err != nil {
			return db2access.Table{}, fmt.Errorf("repositories: column %s.%s: %w", t.name, c[0], err)
		}
		cols = append(cols, col)
	}
	tbl, err := db2access.NewTable(schema, t.name, cols...)
	if err != nil {
		return db2access.Table{}, fmt.Errorf("repositories: table %s: %w", t.name, err)
	}
	return tbl.WithUniqueKey(t.unique)
}

// Tables holds the four tables NW610R and NW620R read; only ORDHDR is written.
type Tables struct {
	Cusmst, Orddtl, Ordhdr, Prdmst db2access.Table
}

// NewTables declares the tables once, from the schema facts. The facts name no schema:
// the tables live in the connection library (DB2_LIBRARY), which is also CURRENT SCHEMA, so
// that library qualifies them.
func NewTables(library string) (Tables, error) {
	var t Tables
	var err error
	specs := []struct {
		dst  *db2access.Table
		spec tableSpec
	}{
		{&t.Cusmst, tableSpec{"CUSMST", [][2]string{
			{"CMCUST", "CHAR(5)"}, {"CMNAME", "CHAR(40)"}, {"CMCONT", "CHAR(30)"}, {"CMTITL", "CHAR(30)"},
			{"CMADDR", "CHAR(60)"}, {"CMCITY", "CHAR(15)"}, {"CMREGN", "CHAR(15)"}, {"CMPOST", "CHAR(10)"},
			{"CMCNTY", "CHAR(15)"}, {"CMPHON", "CHAR(24)"}, {"CMFAX", "CHAR(24)"}, {"CMSTAT", "CHAR(1)"},
			{"CMCRDT", "NUMERIC(6, 0)"}, {"CMCHDT", "NUMERIC(6, 0)"}, {"CMCHUS", "CHAR(10)"},
		}, []string{"CMCUST"}}},
		{&t.Orddtl, tableSpec{"ORDDTL", [][2]string{
			{"ODORD#", "DECIMAL(7, 0)"}, {"ODLIN#", "DECIMAL(3, 0)"}, {"ODPRD#", "DECIMAL(5, 0)"},
			{"ODQTY", "DECIMAL(5, 0)"}, {"ODPRIC", "DECIMAL(9, 2)"}, {"ODDISC", "DECIMAL(3, 2)"},
			{"ODEXT", "DECIMAL(11, 2)"},
		}, []string{"ODORD#", "ODLIN#"}}},
		{&t.Ordhdr, tableSpec{"ORDHDR", [][2]string{
			{"OHORD#", "DECIMAL(7, 0)"}, {"OHCUST", "CHAR(5)"}, {"OHEMP#", "DECIMAL(5, 0)"},
			{"OHODAT", "DECIMAL(7, 0)"}, {"OHRDAT", "DECIMAL(7, 0)"}, {"OHSDAT", "DECIMAL(7, 0)"},
			{"OHSHPV", "CHAR(1)"}, {"OHFRT", "DECIMAL(7, 2)"}, {"OHSNAM", "CHAR(40)"}, {"OHSADR", "CHAR(60)"},
			{"OHSCTY", "CHAR(15)"}, {"OHSREG", "CHAR(15)"}, {"OHSPST", "CHAR(10)"}, {"OHSCNT", "CHAR(15)"},
			{"OHTOTL", "DECIMAL(11, 2)"}, {"OHSTAT", "CHAR(1)"}, {"OHENTU", "CHAR(10)"}, {"OHENTD", "NUMERIC(6, 0)"},
		}, []string{"OHORD#"}}},
		{&t.Prdmst, tableSpec{"PRDMST", [][2]string{
			{"PMPRD#", "DECIMAL(5, 0)"}, {"PMNAME", "CHAR(40)"}, {"PMSUP#", "DECIMAL(5, 0)"},
			{"PMCATG", "NUMERIC(3, 0)"}, {"PMQPU", "CHAR(20)"}, {"PMPRIC", "DECIMAL(9, 2)"},
			{"PMSTCK", "DECIMAL(5, 0)"}, {"PMONOR", "DECIMAL(5, 0)"}, {"PMROLV", "DECIMAL(5, 0)"},
			{"PMDISC", "CHAR(1)"},
		}, []string{"PMPRD#"}}},
	}
	for _, s := range specs {
		if *s.dst, err = s.spec.build(library); err != nil {
			return Tables{}, err
		}
	}
	return t, nil
}

// Written lists the tables the service writes (the journaling check of db2access.Open).
func (t Tables) Written() []db2access.Table { return []db2access.Table{t.Ordhdr} }
