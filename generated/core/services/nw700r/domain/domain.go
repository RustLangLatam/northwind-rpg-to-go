// Package domain holds the customer-list report of NW700R: the customer record the
// primary file CUSMSTL2 delivers, the printer file QSYSPRT and its line layout.
// It imports no transport and no generated protobuf code.
package domain

// Field lengths of the CUSMST record (DDS qddssrc/cusmst.pf), in characters.
const (
	LenCustomer = 5  // CMCUST A(5)
	LenName     = 40 // CMNAME A(40)
	LenCity     = 15 // CMCITY A(15)
	LenCountry  = 15 // CMCNTY A(15)
	LenStatus   = 1  // CMSTAT A(1)
)

// Customer is one record of the primary file CUSMSTL2 (keys CMCNTY, CMCITY, CMCUST),
// reduced to the fields NW700R prints or breaks on.
type Customer struct {
	Number  string // CMCUST
	Name    string // CMNAME
	City    string // CMCITY
	Country string // CMCNTY: control field of level L1
	Status  string // CMSTAT
}
