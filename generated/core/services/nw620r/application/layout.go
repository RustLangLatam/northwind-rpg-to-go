package application

import (
	"fmt"
	"strconv"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw620r/domain"
	"milton_prism/pkg/rpgops"
)

// O-spec spacing of the QSYSPRT records (qrpglesrc/nw620r.rpgle:69-125): the space
// after of each record, the skip before 1 of the first HEADR record, and the space
// before 1 of the first TOTL record.
var (
	headr1Spacing = domain.Spacing{SkipBefore: 1, SpaceAfter: 2}
	headr2Spacing = domain.Spacing{SpaceAfter: 2}
	headr3Spacing = domain.Spacing{SpaceAfter: 1}
	headr4Spacing = domain.Spacing{SpaceAfter: 1}
	headr5Spacing = domain.Spacing{SpaceAfter: 2}
	headr6Spacing = domain.Spacing{SpaceAfter: 2}
	detlSpacing   = domain.Spacing{SpaceAfter: 1}
	totl1Spacing  = domain.Spacing{SpaceBefore: 1, SpaceAfter: 1}
	totl2Spacing  = domain.Spacing{SpaceAfter: 1}
	totl3Spacing  = domain.Spacing{SpaceAfter: 1}
)

// layout carries the fields of the header records.
type layout struct {
	company      rpgops.Char
	header       domain.OrderHeader
	customerName rpgops.Char
	date         cobolnum.Dec // WDATE 6,0
}

// record is one output line under construction: fields are placed by their end position.
type record struct {
	buf []byte
	err error
}

func newRecord() *record {
	blank, err := rpgops.NewChar(domain.LineWidth, "")
	if err != nil {
		return &record{err: err}
	}
	return &record{buf: blank.Bytes()}
}

// put places text so that it ends at column end (1-based), as an O-spec field does.
func (r *record) put(end int, text string) {
	if r.err != nil {
		return
	}
	start := end - len(text)
	if start < 0 || end > len(r.buf) {
		r.err = fmt.Errorf("%w: %q ends at %d", domain.ErrLineWidth, text, end)
		return
	}
	copy(r.buf[start:end], text)
}

func (r *record) char(end int, c rpgops.Char) { r.put(end, c.String()) }

// edit places v edited with the O-spec edit code.
func (r *record) edit(end int, v cobolnum.Dec, code byte) {
	if r.err != nil {
		return
	}
	text, err := rpgops.EditC(v, code)
	if err != nil {
		r.err = err
		return
	}
	r.put(end, text)
}

func (r *record) done() ([]byte, error) { return r.buf, r.err }

// pageDec is PAGE (4,0).
func pageDec(page int) (cobolnum.Dec, error) {
	n, err := cobolnum.ParseNum(strconv.Itoa(page))
	if err != nil {
		return cobolnum.Dec{}, err
	}
	r, err := rpgops.ZAdd(picPage, n, false)
	return r.Dec, err
}

func (l layout) headr1(page int) ([]byte, error) {
	r := newRecord()
	pg, err := pageDec(page)
	if err != nil {
		return nil, err
	}
	r.char(40, l.company)
	r.put(70, "I N V O I C E")
	r.put(76, "PAGE")
	r.edit(80, pg, 'Z')
	return r.done()
}

func (l layout) headr2(int) ([]byte, error) {
	r := newRecord()
	r.put(10, "ORDER NO")
	r.edit(19, l.header.Order, 'Z')
	r.put(30, "DATE")
	r.edit(40, l.date, 'Y')
	r.put(55, "CUSTOMER")
	r.char(61, l.header.Customer)
	return r.done()
}

func (l layout) headr3(int) ([]byte, error) {
	r := newRecord()
	r.put(10, "SOLD TO")
	r.char(52, l.customerName)
	r.put(63, "SHIP TO")
	r.char(104, l.header.ShipName)
	return r.done()
}

func (l layout) headr4(int) ([]byte, error) {
	r := newRecord()
	r.char(104, l.header.ShipAddress)
	return r.done()
}

func (l layout) headr5(int) ([]byte, error) {
	r := newRecord()
	r.char(79, l.header.ShipCity)
	r.char(90, l.header.ShipPostal)
	r.char(106, l.header.ShipCountry)
	return r.done()
}

func (l layout) headr6(int) ([]byte, error) {
	r := newRecord()
	r.put(4, "LN")
	r.put(11, "ITEM")
	r.put(26, "DESCRIPTION")
	r.put(61, "QTY")
	r.put(74, "PRICE")
	r.put(80, "DISC")
	r.put(96, "AMOUNT")
	return r.done()
}

// detl is the DETL record of one line.
func (l layout) detl(ln domain.OrderLine, pmname rpgops.Char, wext cobolnum.Dec) func(int) ([]byte, error) {
	return func(int) ([]byte, error) {
		r := newRecord()
		r.edit(4, ln.Line, 'Z')
		r.edit(11, ln.Product, 'Z')
		r.char(53, pmname)
		r.edit(61, ln.Quantity, '1')
		r.edit(74, ln.Price, '1')
		r.edit(80, ln.Discount, '3')
		r.edit(96, wext, '1')
		return r.done()
	}
}

// printHeader is EXCPT HEADR: the six header records.
func printHeader(s *domain.Spool, l layout) error {
	if err := s.Print(headr1Spacing, l.headr1); err != nil {
		return err
	}
	return printHeaderRest(s, l)
}

func printHeaderRest(s *domain.Spool, l layout) error {
	steps := []struct {
		sp    domain.Spacing
		build func(int) ([]byte, error)
	}{
		{headr2Spacing, l.headr2}, {headr3Spacing, l.headr3}, {headr4Spacing, l.headr4},
		{headr5Spacing, l.headr5}, {headr6Spacing, l.headr6},
	}
	for _, st := range steps {
		if err := s.Print(st.sp, st.build); err != nil {
			return err
		}
	}
	return nil
}

// printTotals is EXCPT TOTL: merchandise, freight and total due.
func printTotals(s *domain.Spool, l layout, wsub, wtot cobolnum.Dec) error {
	rows := []struct {
		sp    domain.Spacing
		label string
		value cobolnum.Dec
	}{
		{totl1Spacing, "MERCHANDISE", wsub},
		{totl2Spacing, "FREIGHT", l.header.Freight},
		{totl3Spacing, "TOTAL DUE", wtot},
	}
	for _, row := range rows {
		err := s.Print(row.sp, func(int) ([]byte, error) {
			r := newRecord()
			r.put(80, row.label)
			r.edit(96, row.value, '1')
			return r.done()
		})
		if err != nil {
			return err
		}
	}
	return nil
}
