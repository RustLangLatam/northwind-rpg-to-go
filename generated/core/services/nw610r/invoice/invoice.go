// Package invoice is the port of the batch program NW620R (print invoice for one order),
// which NW610R reaches through the CL program NW620C with OVRPRTF FILE(QSYSPRT)
// PAGESIZE(66 132) FORMTYPE(INVOICE) SPLFNAME(NWINVOICE) HOLD(*YES).
//
// It renders the O-specs of QSYSPRT exactly: the space and skip of every line, the
// heading group repeated on each page when the overflow indicator is on, and the end
// position of every field. Every record is 132 characters, trailing blanks included.
package invoice

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/pkg/rpgops"
)

// OVRPRTF settings and printer-file facts.
const (
	Program  = "NW620R"
	Splfname = "NWINVOICE" // SPLFNAME
	FormType = "INVOICE"   // FORMTYPE
	PageSize = 66          // PAGESIZE(66 132): lines per page
	Width    = 132         // PAGESIZE(66 132): characters per line
	// OverflowLine is the line whose printing turns *INOF on. The OVRPRTF does not name
	// OVRFLW, so the printer file's own value applies: 60 is the QSYSPRT default.
	// PORT-NOTE: [Overflow line 60 is the QSYSPRT default and unverified on this host] The
	// OVRPRTF leaves OVRFLW alone; 60 is the documented default for a 66-line page and was
	// not measured, so the n-1, n and n+1 line tests pin this constant.
	OverflowLine = 60
)

// Line is one ORDDTL row with the product name CHAIN PRDMST found (blank when none, as
// `93 MOVE *BLANKS PMNAME`).
type Line struct {
	domain.OrderLine
	ProductName string
}

// Input is everything NW620R reads before it prints.
type Input struct {
	Company      string // COMPNM A40 (data area NWCOMP)
	Header       domain.OrderHeader
	CustomerName string // CMNAME A40, blank when CHAIN CUSMST found nothing (`91 MOVE *BLANKS CMNAME`)
	Lines        []Line
}

// Document is the printed result.
type Document struct {
	Text    []byte // the records, one per line, blank lines for spacing, a form feed starts a page
	Records int    // print records (O-spec lines written, not the blank lines of spacing)
	Pages   int
	Total   cobolnum.Dec // WTOT 11,2
	Subtot  cobolnum.Dec // WSUB 11,2
}

var errLayout = errors.New("invoice: a field does not fit its end position")

type spool struct {
	buf      bytes.Buffer
	page     int
	pos      int // line the next record prints on
	last     int // line of the last record written on the page
	records  int
	overflow bool // *INOF
	feed     bool // a form feed starts the next record
	blank    string
}

func newSpool() (*spool, error) {
	b, err := rpgops.NewChar(Width, "")
	if err != nil {
		return nil, err
	}
	return &spool{blank: b.String()}, nil
}

// skipTo1 is "skip before 1": a new page.
func (s *spool) skipTo1() {
	s.page++
	s.pos, s.last, s.feed = 1, 0, true
}

// record prints one O-spec line: space before, the record, space after.
func (s *spool) record(spaceBefore int, rec []rune, spaceAfter int) {
	s.pos += spaceBefore
	if s.pos > PageSize { // the printer starts a new page when the form is full
		s.skipTo1()
	}
	if s.feed {
		s.buf.WriteByte('\f')
		s.feed = false
	}
	for i := s.last + 1; i < s.pos; i++ {
		s.buf.WriteString(s.blank)
		s.buf.WriteByte('\n')
	}
	s.buf.WriteString(string(rec))
	s.buf.WriteByte('\n')
	s.last = s.pos
	s.records++
	if s.pos >= OverflowLine {
		s.overflow = true
	}
	s.pos += spaceAfter
}

type rec struct {
	r   []rune
	err error
}

func (s *spool) newRec() *rec { return &rec{r: []rune(s.blank)} }

// put places text so that its last character is at end position end (1-based).
func (c *rec) put(end int, text string) {
	t := []rune(text)
	start := end - len(t)
	if start < 0 || end > len(c.r) {
		c.err = errLayout
		return
	}
	copy(c.r[start:end], t)
}

func (c *rec) putEdit(end int, v cobolnum.Dec, code byte) {
	s, err := rpgops.EditC(v, code)
	if err != nil {
		c.err = fmt.Errorf("invoice: edit code %c: %w", code, err)
		return
	}
	c.put(end, s)
}

type renderer struct {
	in    Input
	sp    *spool
	wdate cobolnum.Dec
}

func (r *renderer) emit(before int, c *rec, after int) error {
	if c.err != nil {
		return c.err
	}
	r.sp.record(before, c.r, after)
	return nil
}

// headr is EXCPT HEADR: the six heading lines, the first one skipping to a new page.
func (r *renderer) headr() error {
	h, sp := r.in.Header, r.sp
	sp.skipTo1()
	page, _, err := domain.PicPage.ParseDec(strconv.Itoa(sp.page), cobolnum.Truncation)
	if err != nil {
		return err
	}
	c := sp.newRec()
	c.put(40, domain.Fit(40, r.in.Company))
	c.put(70, "I N V O I C E")
	c.put(76, "PAGE")
	c.putEdit(80, page, 'Z')
	if err := r.emit(0, c, 2); err != nil {
		return err
	}
	c = sp.newRec()
	c.put(10, "ORDER NO")
	c.putEdit(19, h.Order, 'Z')
	c.put(30, "DATE")
	c.putEdit(40, r.wdate, 'Y')
	c.put(55, "CUSTOMER")
	c.put(61, domain.Fit(domain.CustLen, h.Customer))
	if err := r.emit(0, c, 2); err != nil {
		return err
	}
	c = sp.newRec()
	c.put(10, "SOLD TO")
	c.put(52, domain.Fit(40, r.in.CustomerName))
	c.put(63, "SHIP TO")
	c.put(104, domain.Fit(40, h.ShipName))
	if err := r.emit(0, c, 1); err != nil {
		return err
	}
	c = sp.newRec()
	c.put(104, domain.Fit(60, h.ShipAddr))
	if err := r.emit(0, c, 1); err != nil {
		return err
	}
	c = sp.newRec()
	c.put(79, domain.Fit(15, h.ShipCity))
	c.put(90, domain.Fit(10, h.ShipPost))
	c.put(106, domain.Fit(15, h.ShipCnty))
	if err := r.emit(0, c, 2); err != nil {
		return err
	}
	c = sp.newRec()
	c.put(4, "LN")
	c.put(11, "ITEM")
	c.put(26, "DESCRIPTION")
	c.put(61, "QTY")
	c.put(74, "PRICE")
	c.put(80, "DISC")
	c.put(96, "AMOUNT")
	return r.emit(0, c, 2)
}

// orderDate is CYYMMDD -> MMDDYY of NW620R: WCYY = OHODAT DIV 10000, WMMDD = MVR,
// WYY = WCYY - 100 when WCYY >= 100, WDATE = WMMDD * 100 + WYY.
func orderDate(ohodat cobolnum.Dec) (cobolnum.Dec, error) {
	wcyy, rem, err := rpgops.Div(domain.PicCY, ohodat.Num(), cobolnum.MustNum("10000"), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	wmmdd, err := rpgops.Mvr(domain.PicMD, rem)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	var wyy rpgops.Result
	if wcyy.Num().Cmp(cobolnum.MustNum("100")) >= 0 {
		wyy, err = rpgops.Sub(domain.PicYY, wcyy.Num(), cobolnum.MustNum("100"), false)
	} else {
		wyy, err = rpgops.ZAdd(domain.PicYY, wcyy.Num(), false)
	}
	if err != nil {
		return cobolnum.Dec{}, err
	}
	wdate, err := rpgops.Mult(domain.PicDate6, wmmdd.Num(), cobolnum.MustNum("100"), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	sum, err := rpgops.Add(domain.PicDate6, wdate.Num(), wyy.Num(), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	return sum.Dec, nil
}

// Render runs NW620R from the DTLKEY loop to the totals and returns the printed pages.
func Render(in Input) (Document, error) {
	sp, err := newSpool()
	if err != nil {
		return Document{}, err
	}
	wdate, err := orderDate(in.Header.Ordered)
	if err != nil {
		return Document{}, err
	}
	r := &renderer{in: in, sp: sp, wdate: wdate}
	if err := r.headr(); err != nil {
		return Document{}, err
	}
	one := cobolnum.MustNum("1")
	wsub := domain.PicMoney.Zero()
	for _, ln := range in.Lines {
		if sp.overflow { // *INOF IFEQ *ON: EXCPT HEADR, SETOFF OF
			if err := r.headr(); err != nil {
				return Document{}, err
			}
			sp.overflow = false
		}
		// NET PRICE ROUNDED FIRST, THEN TIMES QUANTITY
		wpct, err := rpgops.Sub(domain.PicPct, one, ln.Discount.Num(), false)
		if err != nil {
			return Document{}, err
		}
		wnet, err := rpgops.Mult(domain.PicNet, ln.Price.Num(), wpct.Num(), true)
		if err != nil {
			return Document{}, err
		}
		wext, err := rpgops.Mult(domain.PicMoney, wnet.Num(), ln.Quantity.Num(), false)
		if err != nil {
			return Document{}, err
		}
		sum, err := rpgops.Add(domain.PicMoney, wsub.Num(), wext.Num(), false)
		if err != nil {
			return Document{}, err
		}
		wsub = sum.Dec
		c := sp.newRec()
		c.putEdit(4, ln.Line, 'Z')
		c.putEdit(11, ln.Product, 'Z')
		c.put(53, domain.Fit(40, ln.ProductName))
		c.putEdit(61, ln.Quantity, '1')
		c.putEdit(74, ln.Price, '1')
		c.putEdit(80, ln.Discount, '3')
		c.putEdit(96, wext.Dec, '1')
		if err := r.emit(0, c, 1); err != nil {
			return Document{}, err
		}
	}
	wtotR, err := rpgops.Add(domain.PicMoney, wsub.Num(), in.Header.Freight.Num(), false)
	if err != nil {
		return Document{}, err
	}
	wtot := wtotR.Dec
	c := sp.newRec()
	c.put(80, "MERCHANDISE")
	c.putEdit(96, wsub, '1')
	if err := r.emit(1, c, 1); err != nil {
		return Document{}, err
	}
	c = sp.newRec()
	c.put(80, "FREIGHT")
	c.putEdit(96, in.Header.Freight, '1')
	if err := r.emit(0, c, 1); err != nil {
		return Document{}, err
	}
	c = sp.newRec()
	c.put(80, "TOTAL DUE")
	c.putEdit(96, wtot, '1')
	if err := r.emit(0, c, 1); err != nil {
		return Document{}, err
	}
	return Document{Text: sp.buf.Bytes(), Records: sp.records, Pages: sp.page, Total: wtot, Subtot: wsub}, nil
}
