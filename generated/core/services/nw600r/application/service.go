package application

import (
	"context"
	"strconv"
	"strings"
	"time"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw600r/domain"
	"milton_prism/core/services/nw600r/ports"
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/rpgops"
	"milton_prism/pkg/screenstate"
)

// Config is what the program needs from its surroundings.
type Config struct {
	Repo    ports.Repository
	Printer ports.InvoicePrinter
	// Now is the business clock (UDATE): the source system's local time.
	Now func() time.Time
	// User is @USER of the program status data structure: the user the order is entered by.
	User func(ctx context.Context) string
	// Descriptor is the embedded screen descriptor, source of the display station's rules.
	Descriptor []byte
}

// Service is the NW600R order entry program.
type Service struct {
	repo    ports.Repository
	printer ports.InvoicePrinter
	now     func() time.Time
	user    func(context.Context) string
	formats map[string]screenstate.Format
}

// New builds the service; it fails when the descriptor cannot be read.
func New(cfg Config) (*Service, error) {
	formats, err := screenstate.FormatsFromDescriptor(cfg.Descriptor)
	if err != nil {
		return nil, err
	}
	return &Service{repo: cfg.Repo, printer: cfg.Printer, now: cfg.Now, user: cfg.User, formats: formats}, nil
}

// lookups memoizes the product reads of one call: one read per distinct key.
type lookups struct {
	products map[string]productHit
}

type productHit struct {
	product domain.Product
	found   bool
}

func newLookups() *lookups { return &lookups{products: map[string]productHit{}} }

func (s *Service) product(ctx context.Context, m *lookups, number domain.Dec) (domain.Product, bool, error) {
	k := number.Plain()
	if h, ok := m.products[k]; ok {
		return h.product, h.found, nil
	}
	p, found, err := s.repo.Product(ctx, number)
	if err != nil {
		return domain.Product{}, false, err
	}
	m.products[k] = productHit{product: p, found: found}
	return p, found, nil
}

// Start is the program's first call: NEWORD, then EXFMT HDRREC (the first screen is
// shown before anything is read).
func (s *Service) Start() (Result, error) {
	var c domain.Calc
	o := s.newOrder(&c, blankOrder(&c))
	if c.Err != nil {
		return Result{}, domain.Internal(c.Err)
	}
	st := State{Order: o}
	return s.showHeader(st), nil
}

func blankOrder(c *domain.Calc) domain.Order {
	zero := func(p cobolnum.Pic) string { return c.ZAdd(p, c.Lit("0"), false).Plain() }
	o := domain.Order{
		H1Ord: zero(domain.PicOrd), H1Emp: zero(domain.PicEmp), H1Odat: zero(domain.PicDate),
		H1Rdat: zero(domain.PicDate), H1Frt: zero(domain.PicFrt), L0Tot: zero(domain.PicTot),
		L0Frt: zero(domain.PicFrt), LineInd: "0000000000",
	}
	for i := range o.Lines {
		o.Lines[i] = domain.Line{Prd: zero(domain.PicPrd), Qty: zero(domain.PicQty), Prc: zero(domain.PicPrc),
			Dsc: zero(domain.PicDsc), Ext: zero(domain.PicExt)}
	}
	return o
}

// newOrder is the NEWORD subroutine: clear for a new order.
func (s *Service) newOrder(c *domain.Calc, o domain.Order) domain.Order {
	zero := func(p cobolnum.Pic) string { return c.ZAdd(p, c.Lit("0"), false).Plain() }
	o.H1Ord = zero(domain.PicOrd)
	o.H1Cust, o.H1Cnam = "", ""
	o.H1Emp = zero(domain.PicEmp)
	o.H1Enam = ""
	o.H1Odat = c.ZAdd(domain.PicDate, c.Dec(domain.PicDate, s.now().Format("010206")), false).Plain() // UDATE, MMDDYY
	o.H1Rdat = zero(domain.PicDate)
	o.H1Shpv = "1"
	o.H1Shpn = ""
	o.H1Frt = zero(domain.PicFrt)
	o.H1Snam, o.H1Sadr, o.H1Scty, o.H1Sreg, o.H1Spst, o.H1Scnt = "", "", "", "", "", ""
	for i := range o.Lines {
		o.Lines[i] = domain.Line{Prd: zero(domain.PicPrd), Qty: zero(domain.PicQty), Prc: zero(domain.PicPrc),
			Dsc: zero(domain.PicDsc), Ext: zero(domain.PicExt)}
	}
	o.L0Tot = zero(domain.PicTot)
	o.L0Prt = "N"
	return o
}

// showHeader is EXFMT HDRREC: the format is written, then the program waits on it.
func (s *Service) showHeader(st State) Result {
	st.Screen, st.Pending = domain.FormatHeader, ""
	st.Device = st.Device.Wrote(domain.FormatHeader, HeaderValues(st.Order))
	return Result{State: st, Next: domain.FormatHeader, Order: st.Order}
}

// showLines is EXFMT LINREC.
func (s *Service) showLines(st State) Result {
	st.Screen, st.Pending = domain.FormatLines, ""
	st.Device = st.Device.Wrote(domain.FormatLines, LinesValues(st.Order))
	return Result{State: st, Next: domain.FormatLines, Order: st.Order}
}

// end is the program reaching ENDPGM: SETON LR.
func (s *Service) end(st State) Result {
	st.Screen, st.Pending = "", ""
	return Result{State: st, Next: domain.NextReturn, Order: st.Order}
}

// movel is MOVEL of f2 into a character field of length n that holds cur: a shorter f2
// leaves the rest of the field as it was (no P extender).
func movel(n int, cur, f2 string, f2len int) (string, error) {
	res, err := domain.Char(n, cur)
	if err != nil {
		return "", err
	}
	src, err := domain.Char(f2len, f2)
	if err != nil {
		return "", err
	}
	return rpgops.MovelCC(res, src, false).Trimmed(), nil
}

// Header handles a key pressed on HDRREC: the READ half of EXFMT HDRREC and what the
// program does next, up to the next screen. sent holds the request's screen fields by
// proto name. A *screenstate.Refusal is returned when the display station refuses the
// input before the program runs.
func (s *Service) Header(ctx context.Context, st State, key domain.Key, sent map[string]string) (Result, error) {
	if st.Screen != domain.FormatHeader || st.Pending != "" {
		return Result{}, domain.InvalidState("the screen state is not at HDRREC")
	}
	if key == domain.KeyCF10 {
		return Result{}, domain.FieldRange("key CF10 is not a key of HDRREC")
	}
	if err := checkFields(headerSpecs, sent); err != nil {
		return Result{}, err
	}
	dev, in, err := st.Device.Receive(s.formats[domain.FormatHeader], keyName(key), sent)
	if err != nil {
		return Result{}, err
	}
	st.Device = dev

	var c domain.Calc
	o := st.Order
	// The READ of EXFMT puts every input-capable field into the program's fields.
	o.H1Cust = fitIn(&c, 5, in["h1cust"])
	o.H1Emp = c.Dec(domain.PicEmp, in["h1emp"]).Plain()
	o.H1Odat = c.Dec(domain.PicDate, in["h1odat"]).Plain()
	o.H1Rdat = c.Dec(domain.PicDate, in["h1rdat"]).Plain()
	o.H1Shpv = fitIn(&c, 1, in["h1shpv"])
	o.H1Frt = c.Dec(domain.PicFrt, in["h1frt"]).Plain()
	o.H1Snam = fitIn(&c, 40, in["h1snam"])
	o.H1Sadr = fitIn(&c, 60, in["h1sadr"])
	o.H1Scty = fitIn(&c, 15, in["h1scty"])
	o.H1Sreg = fitIn(&c, 15, in["h1sreg"])
	o.H1Spst = fitIn(&c, 10, in["h1spst"])
	o.H1Scnt = fitIn(&c, 15, in["h1scnt"])
	o.H1Msg = "" // MOVE *BLANKS H1MSG
	if c.Err != nil {
		return Result{}, argErr(c.Err)
	}
	st.Order = o

	switch key {
	case domain.KeyCF03, domain.KeyCF12: // *IN03 and *IN12: GOTO ENDPGM
		return s.end(st), nil
	case domain.KeyCF04: // JS97: CALL 'NW190R' PARM H1CUST, then GOTO HDR
		st.Pending = domain.CallNW190
		return Result{State: st, Order: st.Order, Call: &domain.Call{Program: domain.CallNW190, Key: o.H1Cust}}, nil
	}

	o, err = s.editHeader(ctx, o)
	if err != nil {
		return Result{}, err
	}
	st.Order = o
	if o.EditError { // *IN50 CABEQ *ON HDR
		return s.showHeader(st), nil
	}

	o.L0Cust, err = movel(5, o.L0Cust, o.H1Cust, 5)
	if err != nil {
		return Result{}, err
	}
	if o.L0Cnam, err = movel(40, o.L0Cnam, o.H1Cnam, 40); err != nil {
		return Result{}, err
	}
	o.L0Frt = c.ZAdd(domain.PicFrt, c.Dec(domain.PicFrt, o.H1Frt), false).Plain()
	if c.Err != nil {
		return Result{}, domain.Internal(c.Err)
	}
	m := newLookups()
	if o, _, err = s.calc(ctx, m, o); err != nil {
		return Result{}, err
	}
	st.Order = o
	return s.showLines(st), nil
}

// editHeader is the EDTHDR subroutine (it stops at the first error).
func (s *Service) editHeader(ctx context.Context, o domain.Order) (domain.Order, error) {
	var c domain.Calc
	o.EditError, o.CustomerError, o.EmployeeError = false, false, false // SETOFF 50 51 52
	o.OrderDateError, o.RequiredDateError, o.ShipViaError = false, false, false

	cust, found, err := s.repo.Customer(ctx, o.H1Cust)
	if err != nil {
		return o, err
	}
	if !found { // *IN92: SETON 50 51
		o.EditError, o.CustomerError = true, true
		o.H1Msg, err = movel(78, o.H1Msg, "CUSTOMER?", 9)
		return o, err
	}
	if o.H1Cnam, err = movel(40, o.H1Cnam, cust.Name, 40); err != nil {
		return o, err
	}
	if domain.IsBlank(o.H1Snam) { // default ship-to from the customer
		for _, f := range []struct {
			dst *string
			src string
			n   int
		}{{&o.H1Snam, cust.Name, 40}, {&o.H1Sadr, cust.Address, 60}, {&o.H1Scty, cust.City, 15},
			{&o.H1Sreg, cust.Region, 15}, {&o.H1Spst, cust.Postal, 10}, {&o.H1Scnt, cust.Country, 15}} {
			if *f.dst, err = movel(f.n, *f.dst, f.src, f.n); err != nil {
				return o, err
			}
		}
	}
	emp, found, err := s.repo.Employee(ctx, c.ZAdd(domain.PicEmp, c.Dec(domain.PicEmp, o.H1Emp), false)) // WEMP
	if err != nil {
		return o, err
	}
	if !found {
		o.EditError, o.EmployeeError = true, true
		o.H1Msg, err = movel(78, o.H1Msg, "EMPLOYEE?", 9)
		return o, err
	}
	if o.H1Enam, err = movel(30, o.H1Enam, emp.First, 10); err != nil { // MOVEL EMFNAM H1ENAM
		return o, err
	}
	if o.H1Enam, err = domain.Cat(30, o.H1Enam, emp.Last); err != nil { // H1ENAM CAT EMLNAM:1 H1ENAM
		return o, err
	}

	wmdy6 := c.ZAdd(domain.PicDate, c.Dec(domain.PicDate, o.H1Odat), false)
	bad := c.DateCheck(wmdy6) // *IN59
	if c.Err != nil {
		return o, domain.Internal(c.Err)
	}
	if bad || domain.Zero(wmdy6) {
		o.EditError, o.OrderDateError = true, true
		o.H1Msg, err = movel(78, o.H1Msg, "ORDER DATE?", 11)
		return o, err
	}
	wmdy6 = c.ZAdd(domain.PicDate, c.Dec(domain.PicDate, o.H1Rdat), false)
	if bad = c.DateCheck(wmdy6); bad {
		o.EditError, o.RequiredDateError = true, true
		o.H1Msg, err = movel(78, o.H1Msg, "REQ DATE?", 9)
		return o, err
	}
	if c.Err != nil {
		return o, domain.Internal(c.Err)
	}
	wcode, err := movel(10, "", o.H1Shpv, 1) // WCODE blank, MOVEL H1SHPV
	if err != nil {
		return o, err
	}
	desc, found, err := s.repo.ShipVia(ctx, wcode) // CHAIN SHPKEY, WTYPE 'SHP'
	if err != nil {
		return o, err
	}
	if !found {
		o.EditError, o.ShipViaError = true, true
		o.H1Msg, err = movel(78, o.H1Msg, "SHIP VIA?", 9)
		return o, err
	}
	o.H1Shpn, err = movel(30, o.H1Shpn, desc, 60) // MOVEL CTDESC H1SHPN
	return o, err
}

// calc is the CALC subroutine: look up the products, default the price, extend and
// total. It returns the order and WTOT.
func (s *Service) calc(ctx context.Context, m *lookups, o domain.Order) (domain.Order, domain.Dec, error) {
	var c domain.Calc
	o.EditError = false // SETOFF 50
	wtot := c.ZAdd(domain.PicTot, c.Lit("0"), false)
	ind, err := rpgops.MoveAIndicators([]byte(o.LineInd), 1, mustChar(&c, 10, "0000000000")) // MOVEA '0000000000' *IN(61)
	if err != nil {
		return o, wtot, domain.Internal(err)
	}
	for i := range o.Lines { // 1 DO 10 I
		ln := &o.Lines[i]
		prd := c.Dec(domain.PicPrd, ln.Prd)
		if domain.Zero(prd) {
			ln.Nam = ""
			ln.Ext = c.ZAdd(domain.PicExt, c.Lit("0"), false).Plain()
			continue
		}
		wprd := c.ZAdd(domain.PicPrd, prd, false)
		if c.Err != nil {
			return o, wtot, domain.Internal(c.Err)
		}
		prod, found, err := s.product(ctx, m, wprd)
		if err != nil {
			return o, wtot, err
		}
		if !found { // *IN93
			if ln.Nam, err = movel(25, ln.Nam, "*NOT FOUND", 10); err != nil {
				return o, wtot, err
			}
			ln.Ext = c.ZAdd(domain.PicExt, c.Lit("0"), false).Plain()
			o.EditError = true
			j := c.Add(domain.PicLine, c.Dec(domain.PicLine, strconv.Itoa(i+1)), c.Lit("60"), false) // I ADD 60 J
			if c.Err != nil {
				return o, wtot, domain.Internal(c.Err)
			}
			jv, perr := strconv.Atoi(j.Plain())
			if perr != nil {
				return o, wtot, domain.Internal(perr)
			}
			at, ierr := rpgops.IndicatorOffset(jv, 61, 70)
			if ierr != nil {
				return o, wtot, domain.Internal(ierr)
			}
			ind[at] = '1' // MOVE *ON *IN(J)
			continue
		}
		if ln.Nam, err = movel(25, ln.Nam, prod.Name, 40); err != nil {
			return o, wtot, err
		}
		if domain.Zero(c.Dec(domain.PicPrc, ln.Prc)) {
			ln.Prc = c.ZAdd(domain.PicPrc, prod.Price, false).Plain()
		}
		if domain.Zero(c.Dec(domain.PicQty, ln.Qty)) {
			ln.Qty = c.ZAdd(domain.PicQty, c.Lit("1"), false).Plain()
		}
		ext := c.Extend(c.Dec(domain.PicPrc, ln.Prc), c.Dec(domain.PicQty, ln.Qty), c.Dec(domain.PicDsc, ln.Dsc))
		ln.Ext = ext.Plain()
		wtot = c.Add(domain.PicTot, wtot, ext, false)
		if c.Err != nil {
			return o, wtot, domain.Internal(c.Err)
		}
	}
	o.LineInd = string(ind)
	o.L0Tot = c.ZAdd(domain.PicTot, wtot, false).Plain()
	if c.Err != nil {
		return o, wtot, domain.Internal(c.Err)
	}
	if o.EditError {
		if o.L0Msg, err = movel(78, o.L0Msg, "CHECK ITEMS", 11); err != nil {
			return o, wtot, err
		}
	}
	return o, wtot, nil
}

func mustChar(c *domain.Calc, n int, s string) rpgops.Char {
	ch, err := rpgops.NewChar(n, s)
	if err != nil {
		c.Err = err
	}
	return ch
}

// Lines handles a key pressed on LINREC.
func (s *Service) Lines(ctx context.Context, st State, key domain.Key, sent map[string]string) (Result, error) {
	if st.Screen != domain.FormatLines || st.Pending != "" {
		return Result{}, domain.InvalidState("the screen state is not at LINREC")
	}
	if err := checkFields(lineSpecs(), sent); err != nil {
		return Result{}, err
	}
	dev, in, err := st.Device.Receive(s.formats[domain.FormatLines], keyName(key), sent)
	if err != nil {
		return Result{}, err
	}
	st.Device = dev

	var c domain.Calc
	o := st.Order
	for i := range o.Lines {
		n := lineSuffix(i)
		o.Lines[i].Prd = c.Dec(domain.PicPrd, in["lprd"+n]).Plain()
		o.Lines[i].Qty = c.Dec(domain.PicQty, in["lqty"+n]).Plain()
		o.Lines[i].Prc = c.Dec(domain.PicPrc, in["lprc"+n]).Plain()
		o.Lines[i].Dsc = c.Dec(domain.PicDsc, in["ldsc"+n]).Plain()
	}
	o.L0Prt = fitIn(&c, 1, in["l0prt"])
	o.L0Msg = "" // MOVE *BLANKS L0MSG
	if c.Err != nil {
		return Result{}, argErr(c.Err)
	}
	st.Order = o

	switch key {
	case domain.KeyCF03: // GOTO ENDPGM
		return s.end(st), nil
	case domain.KeyCF12: // GOTO HDR
		return s.showHeader(st), nil
	case domain.KeyCF04: // JS97: EXSR PRMPRD (CALL 'NW490R' PARM WPRD, WPRD zeroed first)
		st.Pending = domain.CallNW490
		return Result{State: st, Order: st.Order, Call: &domain.Call{Program: domain.CallNW490, Product: c.ZAdd(domain.PicPrd, c.Lit("0"), false).Plain()}}, nil
	}

	m := newLookups()
	o, wtot, err := s.calc(ctx, m, o)
	if err != nil {
		return Result{}, err
	}
	st.Order = o
	if o.EditError || key != domain.KeyCF10 { // *IN50 CABEQ *ON LIN; N10 GOTO LIN
		return s.showLines(st), nil
	}
	if domain.Zero(wtot) {
		if o.L0Msg, err = movel(78, o.L0Msg, "NO ITEMS", 8); err != nil {
			return Result{}, err
		}
		st.Order = o
		return s.showLines(st), nil
	}
	spooled, o, err := s.writeOrder(ctx, m, o, wtot)
	if err != nil {
		return Result{}, err
	}
	st.Order = o
	res := s.showHeader(st)
	res.Spooled = spooled
	return res, nil
}

// Resume goes on after the CALL the program stopped at; returned is what the called
// program handed back.
func (s *Service) Resume(ctx context.Context, st State, returned domain.Call) (Result, error) {
	var c domain.Calc
	switch st.Pending {
	case domain.CallNW190:
		if returned.Program != domain.CallNW190 {
			return Result{}, domain.InvalidState("the call that was opened is NW190R")
		}
		key, err := domain.Fit(5, returned.Key)
		if err != nil {
			return Result{}, err
		}
		st.Order.H1Cust = key        // the parameter is H1CUST itself
		return s.showHeader(st), nil // GOTO HDR
	case domain.CallNW490:
		if returned.Program != domain.CallNW490 {
			return Result{}, domain.InvalidState("the call that was opened is NW490R")
		}
		if err := checkNumber("PKEY", returned.Product, 5, 0, true); err != nil {
			return Result{}, err
		}
		wprd := c.ZAdd(domain.PicPrd, c.Dec(domain.PicPrd, returned.Product), false)
		o := st.Order
		if !domain.Zero(wprd) {
			idx := -1
			for i := range o.Lines { // 0 LOOKUP XPRD(I) from I = 1
				if domain.Zero(c.Dec(domain.PicPrd, o.Lines[i].Prd)) {
					idx = i
					break
				}
			}
			o.LookupFound = idx >= 0 // *IN81
			if idx >= 0 {
				o.Lines[idx].Prd = wprd.Plain()
			} else {
				var err error
				if o.L0Msg, err = movel(78, o.L0Msg, "ORDER FULL", 10); err != nil {
					return Result{}, err
				}
			}
		}
		if c.Err != nil {
			return Result{}, domain.Internal(c.Err)
		}
		o, _, err := s.calc(ctx, newLookups(), o)
		if err != nil {
			return Result{}, err
		}
		st.Order = o
		return s.showLines(st), nil // GOTO LIN
	}
	return Result{}, domain.InvalidState("the program is not stopped at a CALL")
}

// writeOrder is the WRTORD subroutine: number, header, lines, stock, print, message,
// then NEWORD.
func (s *Service) writeOrder(ctx context.Context, m *lookups, o domain.Order, wtot domain.Dec) ([]domain.Spool, domain.Order, error) {
	var c domain.Calc
	// IN *LOCK NXTORD, Z-ADD NXTORD WORD, ADD 1 NXTORD, OUT NXTORD: one call; the field
	// after the ADD is what comes back, the value IN read is that minus 1.
	nxt, err := s.repo.NextOrder(ctx)
	if err != nil {
		return nil, o, err
	}
	word := c.Sub(domain.PicOrd, nxt, c.Lit("1"), false)

	h := domain.OrderHeader{
		Order:    word,
		Customer: o.H1Cust,
		Employee: c.Dec(domain.PicEmp, o.H1Emp),
	}
	h.OrderDate = c.CvtCym(c.ZAdd(domain.PicDate, c.Dec(domain.PicDate, o.H1Odat), false))
	h.RequiredDate = c.ZAdd(domain.PicCymd, c.Lit("0"), false)
	if rd := c.Dec(domain.PicDate, o.H1Rdat); !domain.Zero(rd) {
		h.RequiredDate = c.CvtCym(c.ZAdd(domain.PicDate, rd, false))
	}
	h.ShippedDate = c.ZAdd(domain.PicCymd, c.Lit("0"), false)
	h.ShipVia = o.H1Shpv
	h.Freight = c.Dec(domain.PicFrt, o.H1Frt)
	h.ShipName, h.ShipAddress, h.ShipCity = o.H1Snam, o.H1Sadr, o.H1Scty
	h.ShipRegion, h.ShipPostal, h.ShipCountry = o.H1Sreg, o.H1Spst, o.H1Scnt
	h.Total = c.ZAdd(domain.PicTot, wtot, false) // OHTOTL = ITEMS ONLY (FREIGHT NOT INCLUDED)
	h.Status = "O"
	h.EnteredBy, err = domain.Fit(10, s.user(ctx))
	if err != nil {
		return nil, o, err
	}
	h.EnteredDate = c.ZAdd(domain.PicEntD, c.Dec(domain.PicDate, s.now().Format("010206")), false) // MOVE UDATE OHENTD
	if c.Err != nil {
		return nil, o, domain.Internal(c.Err)
	}

	var lines []domain.OrderLine
	wlin := c.ZAdd(domain.PicLine, c.Lit("0"), false)
	for _, ln := range o.Lines {
		prd := c.Dec(domain.PicPrd, ln.Prd)
		if domain.Zero(prd) {
			continue
		}
		wlin = c.Add(domain.PicLine, wlin, c.Lit("1"), false)
		disc, _ := c.Div(domain.PicDisc, c.Dec(domain.PicDsc, ln.Dsc), c.Lit("100"), false)
		lines = append(lines, domain.OrderLine{
			Order: word, Line: wlin, Product: prd,
			Quantity: c.ZAdd(domain.PicQty, c.Dec(domain.PicQty, ln.Qty), false),
			Price:    c.ZAdd(domain.PicPrice, c.Dec(domain.PicPrc, ln.Prc), false),
			Discount: disc,
			Extended: c.ZAdd(domain.PicTot, c.Dec(domain.PicExt, ln.Ext), false),
		})
	}
	if c.Err != nil {
		return nil, o, domain.Internal(c.Err)
	}

	// PORT-NOTE: [Stock is updated optimistically, not under the 5250 record lock] RKM02 CHAINs
	// PRDMST with the record locked (UF file) and UPDATEs it at once; a stateless service holds
	// no lock, so the UPDATE names the key and the PMSTCK that was read, inside the unit of
	// work. 0 rows affected means another job changed the product: nothing is kept (the unit of
	// work is rolled back) and the call fails Aborted, where the original would have waited for
	// the lock. A product record read twice in one order is tracked in memory, so the second
	// line sees the first line's stock as the locked record would show it.
	err = s.repo.Write(ctx, func(u ports.UnitOfWork) error {
		if err := u.InsertHeader(ctx, h); err != nil {
			return err
		}
		stock := map[string]domain.Dec{} // PMSTCK as this unit of work holds it, per product
		for _, l := range lines {
			if err := u.InsertLine(ctx, l); err != nil {
				return err
			}
			key := l.Product.Plain()
			cur, seen := stock[key]
			if !seen {
				p, found, err := u.Product(ctx, l.Product) // RKM02: CHAIN PRDMSTR
				if err != nil {
					return err
				}
				if !found { // *IN93: the line is written, the stock is not relieved
					continue
				}
				cur = p.Stock
			}
			var sc domain.Calc
			next := sc.Sub(domain.PicStock, cur, l.Quantity, false) // PMSTCK SUB XQTY PMSTCK
			if sc.Err != nil {
				return domain.Internal(sc.Err)
			}
			ok, err := u.UpdateStock(ctx, l.Product, cur, next)
			if err != nil {
				return err
			}
			if !ok {
				return domain.StockConflict()
			}
			stock[key] = next
		}
		return nil
	})
	if err != nil {
		return nil, o, err
	}

	// PORT-NOTE: [FEOD is the commit of the unit of work] RKM90 forced the blocked ORDHDR and
	// ORDDTL records to disk before the invoice reads them; the unit of work has committed
	// when Write returns, so the print below reads both tables with the order in them.
	var spooled []domain.Spool
	if strings.TrimRight(o.L0Prt, " ") == "Y" {
		spooled = s.printInvoice(ctx, word)
	}
	// MOVE WORD WORDA, then 'ORDER' CAT WORDA:1 H1MSG and H1MSG CAT 'ENTERED':1 H1MSG.
	numeric, err := rpgops.NewNumeric(7, 0, word.Plain())
	if err != nil {
		return nil, o, domain.Internal(err)
	}
	worda := rpgops.MoveNC(mustChar(&c, 7, ""), numeric, false)
	if c.Err != nil {
		return nil, o, domain.Internal(c.Err)
	}
	if o.H1Msg, err = domain.Cat(78, "ORDER", worda.String()); err != nil {
		return nil, o, err
	}
	if o.H1Msg, err = domain.Cat(78, o.H1Msg, "ENTERED"); err != nil {
		return nil, o, err
	}
	var nc domain.Calc
	o = s.newOrder(&nc, o) // EXSR NEWORD
	if nc.Err != nil {
		return nil, o, domain.Internal(nc.Err)
	}
	return spooled, o, nil
}

// printInvoice is CALL 'NW620C' PARM WORD. The CL monitors every message (MONMSG
// CPF0000), so a print that fails leaves the screen saying the order was entered with
// nothing printed: the error is logged and no spooled file is reported.
//
// PORT-NOTE: [A failed print is swallowed like the CL's MONMSG] NW620C ends with the
// monitored messages ignored, so the order message stays ORDER nnnnnnn ENTERED whatever the
// printer did; verified by reading qclsrc/nw620c.clp (MONMSG CPF0000 after CALL and DLTOVR).
func (s *Service) printInvoice(ctx context.Context, order domain.Dec) []domain.Spool {
	spools, err := s.printer.Print(ctx, order)
	if err != nil {
		applog.Warning("nw600r: the invoice print failed and was ignored, as NW620C's MONMSG does")
		applog.Debugf("nw600r: the invoice print failed: cause=%q", err.Error())
		return nil
	}
	return spools
}
