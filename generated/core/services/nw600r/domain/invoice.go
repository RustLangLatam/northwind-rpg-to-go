package domain

import (
	"fmt"
	"strings"

	"milton_prism/pkg/rpgops"
)

// Printer file facts of NW620C's OVRPRTF and NW620R's O-specs.
const (
	InvoiceProgram  = "NW620R"
	InvoiceSplName  = "NWINVOICE"
	InvoiceFormType = "INVOICE"
	invoiceWidth    = 132
	invoicePageLen  = 66
	// invoiceOverflow is the overflow line: PORT-NOTE: unverified. OVRPRTF gives no
	// OVRFLW, so the default for a 66-line page (60) is assumed; no replay compared it.
	invoiceOverflow = 60
)

// InvoiceLine is one ORDDTL record of the order with the PRDMST name its line prints.
type InvoiceLine struct {
	Line, Product, Quantity, Price, Discount Dec
	ProductName                              string // blank when the product is not found
}

// InvoiceData is what NW620R reads for one order.
type InvoiceData struct {
	Header       OrderHeader
	CustomerName string // CMNAME; blank when the customer is not found
	Company      string // the NWCOMP data area, 40 characters
	Lines        []InvoiceLine
}

// Invoice is the printed file: its fixed-length records and the number of O-spec records.
type Invoice struct {
	Text    string // pages separated by a form feed, every line 132 characters
	Records int
}

type invField struct {
	end  int
	text string
}

// invPrinter reproduces the printer file's line and page handling.
type invPrinter struct {
	pages    []map[int]string
	page     map[int]string
	line     int
	pageNo   int
	overflow bool
	records  int
	err      error
}

func (p *invPrinter) newPage() {
	p.page = map[int]string{}
	p.pages = append(p.pages, p.page)
	p.line = 0
}

// emit prints one O-spec record: skip before, space before, the fields, space after.
func (p *invPrinter) emit(skipBefore, spaceBefore, spaceAfter int, fields ...invField) {
	if p.err != nil {
		return
	}
	if p.page == nil {
		p.newPage()
	}
	if skipBefore > 0 {
		if p.line >= skipBefore {
			p.newPage()
		}
		p.line = skipBefore
		if skipBefore == 1 {
			p.pageNo++
		}
	}
	p.line += spaceBefore
	if p.line > invoicePageLen {
		p.newPage()
		p.line = 1
	}
	if p.line < 1 {
		p.line = 1
	}
	buf := []byte(strings.Repeat(" ", invoiceWidth))
	for _, f := range fields {
		start := f.end - len(f.text)
		if start < 0 || f.end > invoiceWidth {
			p.err = fmt.Errorf("invoice field of %d characters does not fit before position %d", len(f.text), f.end)
			return
		}
		copy(buf[start:], f.text)
	}
	p.page[p.line] = string(buf)
	p.records++
	if p.line >= invoiceOverflow {
		p.overflow = true
	}
	p.line += spaceAfter
}

func (p *invPrinter) text() string {
	var sb strings.Builder
	for i, pg := range p.pages {
		if i > 0 {
			sb.WriteByte('\f')
		}
		last := 0
		for n := range pg {
			last = max(last, n)
		}
		blank := strings.Repeat(" ", invoiceWidth)
		for n := 1; n <= last; n++ {
			l, ok := pg[n]
			if !ok {
				l = blank
			}
			sb.WriteString(l)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func lit(end int, s string) invField { return invField{end: end, text: s} }

// RenderInvoice is NW620R after its CHAINs: it computes the amounts and prints the
// O-spec records exactly as the program does.
//
// PORT-NOTE: [Invoice layout follows the O-specs; the printer model is unverified] Space,
// skip, field end positions and edit codes are taken from the O-specs of NW620R; edit codes
// follow the Reference table (assumed, not measured for O-specs) through rpgops.EditC. The
// PAGE count (one per skip to line 1) and the overflow line (60) are unverified until a
// replay compares the printed report.
func RenderInvoice(d InvoiceData) (Invoice, error) {
	var c Calc
	p := &invPrinter{}
	h := d.Header

	chr := func(n int, s string) string {
		ch, err := Char(n, s)
		if err != nil {
			c.fail(err)
			return ""
		}
		return ch.String()
	}
	edit := func(v Dec, code byte) string {
		s, err := rpgops.EditC(v, code)
		if err != nil {
			c.fail(err)
		}
		return s
	}

	// CYYMMDD to MMDDYY (JS99).
	cyy, rem := c.Div(PicCyy, h.OrderDate, c.Lit("10000"), false)
	mmdd := c.Mvr(PicMMDD, rem)
	yy := cyy
	if cyy.Cmp(c.Lit("100")) >= 0 {
		yy = c.Sub(PicMM, cyy, c.Lit("100"), false)
	} else {
		yy = c.ZAdd(PicMM, cyy, false)
	}
	wdate := c.Mult(PicDate, mmdd, c.Lit("100"), false)
	wdate = c.Add(PicDate, wdate, yy, false)

	company := chr(40, d.Company)
	heading := func() {
		pageNo := c.Dec(pic(4, 0), fmt.Sprint(p.pageNo+1))
		p.emit(1, 0, 2, invField{40, company}, lit(70, "I N V O I C E"), lit(76, "PAGE"), invField{80, edit(pageNo, 'Z')})
		p.emit(0, 0, 2, lit(10, "ORDER NO"), invField{19, edit(h.Order, 'Z')}, lit(30, "DATE"), invField{40, edit(wdate, 'Y')},
			lit(55, "CUSTOMER"), invField{61, chr(5, h.Customer)})
		p.emit(0, 0, 1, lit(10, "SOLD TO"), invField{52, chr(40, d.CustomerName)}, lit(63, "SHIP TO"), invField{104, chr(40, h.ShipName)})
		p.emit(0, 0, 1, invField{104, chr(60, h.ShipAddress)})
		p.emit(0, 0, 2, invField{79, chr(15, h.ShipCity)}, invField{90, chr(10, h.ShipPostal)}, invField{106, chr(15, h.ShipCountry)})
		p.emit(0, 0, 2, lit(4, "LN"), lit(11, "ITEM"), lit(26, "DESCRIPTION"), lit(61, "QTY"), lit(74, "PRICE"), lit(80, "DISC"), lit(96, "AMOUNT"))
	}
	heading()
	p.overflow = false // the indicator is only tested after the first heading

	wsub := c.Lit("0")
	wsub = c.ZAdd(PicTot, wsub, false)
	for _, l := range d.Lines {
		if p.overflow {
			heading()
			p.overflow = false
		}
		wpct := c.Sub(PicPct, c.Lit("1"), l.Discount, false)
		wnet := c.Mult(PicNet, l.Price, wpct, true)
		wext := c.Mult(PicTot, wnet, l.Quantity, false)
		wsub = c.Add(PicTot, wsub, wext, false)
		p.emit(0, 0, 1, invField{4, edit(l.Line, 'Z')}, invField{11, edit(l.Product, 'Z')}, invField{53, chr(40, l.ProductName)},
			invField{61, edit(l.Quantity, '1')}, invField{74, edit(l.Price, '1')}, invField{80, edit(l.Discount, '3')}, invField{96, edit(wext, '1')})
	}
	wtot := c.Add(PicTot, wsub, h.Freight, false)
	p.emit(0, 1, 1, lit(80, "MERCHANDISE"), invField{96, edit(wsub, '1')})
	p.emit(0, 0, 1, lit(80, "FREIGHT"), invField{96, edit(h.Freight, '1')})
	p.emit(0, 0, 1, lit(80, "TOTAL DUE"), invField{96, edit(wtot, '1')})

	if c.Err != nil {
		return Invoice{}, c.Err
	}
	if p.err != nil {
		return Invoice{}, p.err
	}
	return Invoice{Text: p.text(), Records: p.records}, nil
}
