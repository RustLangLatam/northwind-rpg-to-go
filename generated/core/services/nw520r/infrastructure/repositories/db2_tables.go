// Package repositories implements the ports over Db2 for i through
// milton_prism/pkg/db2access, the only way this service touches the database.
package repositories

import (
	"fmt"

	"milton_prism/pkg/db2access"
)

// Tables are the three files of the program as the schema facts declare them. DDS fields
// are NOT NULL WITH DEFAULT (blanks or zeros).
type Tables struct {
	Codtbl, Cusdem, Cusmst db2access.Table
}

// NewTables declares the tables in schema. The facts name none, so main passes the
// connection's default library (DB2_LIBRARY), where an unqualified name resolves anyway.
func NewTables(schema string) (Tables, error) {
	col := func(name, typ, dft string) db2access.Column {
		c, err := db2access.ColumnFromFacts(name, typ, "NOT_NULL", true, dft)
		if err != nil {
			panic(fmt.Sprintf("repositories: column %s: %v", name, err)) // a constant of this file
		}
		return c
	}
	var t Tables
	var err error
	if t.Codtbl, err = db2access.NewTable(schema, "CODTBL",
		col("CTTYPE", "CHAR(3)", "BLANKS"), col("CTCODE", "CHAR(10)", "BLANKS"),
		col("CTDESC", "CHAR(60)", "BLANKS"), col("CTALT1", "CHAR(30)", "BLANKS"),
		col("CTALT2", "CHAR(10)", "BLANKS")); err != nil {
		return Tables{}, err
	}
	if t.Codtbl, err = t.Codtbl.WithUniqueKey([]string{"CTTYPE", "CTCODE"}); err != nil {
		return Tables{}, err
	}
	if t.Cusdem, err = db2access.NewTable(schema, "CUSDEM",
		col("CDCUST", "CHAR(5)", "BLANKS"), col("CDTYPE", "CHAR(10)", "BLANKS")); err != nil {
		return Tables{}, err
	}
	if t.Cusdem, err = t.Cusdem.WithUniqueKey([]string{"CDCUST", "CDTYPE"}); err != nil {
		return Tables{}, err
	}
	if t.Cusmst, err = db2access.NewTable(schema, "CUSMST",
		col("CMCUST", "CHAR(5)", "BLANKS"), col("CMNAME", "CHAR(40)", "BLANKS"),
		col("CMCONT", "CHAR(30)", "BLANKS"), col("CMTITL", "CHAR(30)", "BLANKS"),
		col("CMADDR", "CHAR(60)", "BLANKS"), col("CMCITY", "CHAR(15)", "BLANKS"),
		col("CMREGN", "CHAR(15)", "BLANKS"), col("CMPOST", "CHAR(10)", "BLANKS"),
		col("CMCNTY", "CHAR(15)", "BLANKS"), col("CMPHON", "CHAR(24)", "BLANKS"),
		col("CMFAX", "CHAR(24)", "BLANKS"), col("CMSTAT", "CHAR(1)", "BLANKS"),
		col("CMCRDT", "NUMERIC(6, 0)", "ZEROS"), col("CMCHDT", "NUMERIC(6, 0)", "ZEROS"),
		col("CMCHUS", "CHAR(10)", "BLANKS")); err != nil {
		return Tables{}, err
	}
	if t.Cusmst, err = t.Cusmst.WithUniqueKey([]string{"CMCUST"}); err != nil {
		return Tables{}, err
	}
	return t, nil
}

// Written lists the tables the service writes: only CUSDEM (WRITE and DELETE).
func (t Tables) Written() []db2access.Table { return []db2access.Table{t.Cusdem} }
