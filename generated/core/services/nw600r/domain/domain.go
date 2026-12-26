package domain

// Screen formats of NW600D.
const (
	FormatHeader = "HDRREC"
	FormatLines  = "LINREC"
	NextReturn   = "return"
)

// Key is the key that submitted a screen.
type Key int

// The keys of the display file.
const (
	KeyEnter Key = iota
	KeyCF03
	KeyCF12
	KeyCF04
	KeyCF10
)

// Pending calls of other screen programs.
const (
	CallNone  = ""
	CallNW190 = "NW190R" // customer prompt (F4 on the header)
	CallNW490 = "NW490R" // product prompt (F4 on the lines)
)

// Line is element I of the X arrays that overlay the ten screen lines. Numbers are plain
// decimal text of the field's picture; names are kept without their blank padding.
type Line struct {
	Prd string `json:"p"` // XPRD, 5,0
	Nam string `json:"n"` // XNAM, 25 characters
	Qty string `json:"q"` // XQTY, 5,0
	Prc string `json:"c"` // XPRC, 7,2
	Dsc string `json:"d"` // XDSC, 2,0
	Ext string `json:"e"` // XEXT, 9,2
}

// Order is the program's static fields: what NW600R keeps from one EXFMT to the next.
// Character fields are stored without trailing blanks (the program's blank padding is
// restored by the single-byte Char type when they are used).
type Order struct {
	H1Ord  string `json:"ord"` // 7,0
	H1Cust string `json:"cus"` // 5
	H1Emp  string `json:"emp"` // 5,0
	H1Odat string `json:"od"`  // 6,0 MMDDYY
	H1Rdat string `json:"rd"`  // 6,0 MMDDYY
	H1Shpv string `json:"shv"` // 1
	H1Frt  string `json:"frt"` // 7,2
	H1Cnam string `json:"cnm"` // 40
	H1Enam string `json:"enm"` // 30
	H1Shpn string `json:"shn"` // 30
	H1Snam string `json:"snm"` // 40
	H1Sadr string `json:"sad"` // 60
	H1Scty string `json:"sct"` // 15
	H1Sreg string `json:"sre"` // 15
	H1Spst string `json:"spo"` // 10
	H1Scnt string `json:"scn"` // 15
	H1Msg  string `json:"hm"`  // 78

	L0Cust string `json:"lcu"` // 5
	L0Cnam string `json:"lcn"` // 40
	L0Tot  string `json:"lt"`  // 11,2
	L0Frt  string `json:"lf"`  // 7,2
	L0Prt  string `json:"lp"`  // 1
	L0Msg  string `json:"lm"`  // 78

	Lines [10]Line `json:"ln"`

	// Indicators the program keeps (they are static, like every RPG field). 50 is the edit
	// error found; 51 to 55 condition DSPATR(RI PC) of H1CUST, H1EMP, H1ODAT, H1RDAT and
	// H1SHPV; 81 is the LOOKUP result of the product prompt. Indicators 61 to 70, which
	// condition DSPATR(RI PC) of LPRD01 to LPRD10, are the one range the program reaches
	// by index (*IN(J), J = I + 60): LineInd holds exactly that range, 61 at index 0,
	// '1' on and '0' off, as MOVEA fills it.
	EditError         bool   `json:"i50"`
	CustomerError     bool   `json:"i51"`
	EmployeeError     bool   `json:"i52"`
	OrderDateError    bool   `json:"i53"`
	RequiredDateError bool   `json:"i54"`
	ShipViaError      bool   `json:"i55"`
	LineInd           string `json:"i6"`
	LookupFound       bool   `json:"i81"`
}

// Customer is the CUSMST record fields the program reads.
type Customer struct {
	Name, Address, City, Region, Postal, Country string
}

// Employee is the EMPMST record fields the program reads.
type Employee struct{ First, Last string }

// Product is the PRDMST record fields the program reads: the name, the unit price
// (9,2) and the stock on hand (5,0).
type Product struct {
	Name  string
	Price Dec
	Stock Dec
}

// OrderHeader is the ORDHDR record WRTORD writes.
type OrderHeader struct {
	Order, Employee, OrderDate, RequiredDate, ShippedDate, Total, EnteredDate Dec
	Customer, ShipVia, EnteredBy, Status                                      string
	Freight                                                                   Dec
	ShipName, ShipAddress, ShipCity, ShipRegion, ShipPostal, ShipCountry      string
}

// OrderLine is the ORDDTL record WRTORD writes.
type OrderLine struct {
	Order, Line, Product, Quantity, Price, Discount, Extended Dec
}

// Spool is one spooled file the print produced.
type Spool struct {
	Program, Name string
	Records       int
}

// Call is a CALL of another screen program the program stops at.
type Call struct {
	Program string
	Key     string // PKEY handed to NW190R (5 characters)
	Product string // PKEY handed to NW490R (5,0), plain decimal text
}
