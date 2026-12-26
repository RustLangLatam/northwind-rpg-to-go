// Package application is the NW610R order inquiry: the RPG mainline, LODSFL, PRCOPT,
// CANORD, DSPORD, PRTORD and CYMMDY ported as a stateless screen service. The calls are
// key presses: what the 5250 program keeps in its static fields travels in the sealed
// screen_state.
package application

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/core/services/nw610r/invoice"
	"milton_prism/core/services/nw610r/ports"
	applog "milton_prism/pkg/log"
	"milton_prism/pkg/rpgops"
	"milton_prism/pkg/screenstate"
)

// Key is the key that submitted a screen (the contract's Nw610rKey).
type Key int

// The keys of NW610D: Enter, CF03 (indicator 03), CF12 (12) and CF05 (05, SFLCTL only).
const (
	KeyEnter Key = iota
	KeyCF03
	KeyCF12
	KeyCF05
)

func (k Key) device() string {
	switch k {
	case KeyCF03:
		return "CF03"
	case KeyCF12:
		return "CF12"
	case KeyCF05:
		return "CF05"
	}
	return "ENTER"
}

// RollMessage is the system message of paging past the first or last record.
const RollMessage = "Roll up or down past the first or last record."

// Deps are the service's collaborators.
type Deps struct {
	Repo       ports.OrderRepository
	Spool      ports.SpoolWriter
	State      screenstate.Config
	Descriptor []byte
}

// Service is the application layer.
type Service struct {
	repo       ports.OrderRepository
	spool      ports.SpoolWriter
	cfg        screenstate.Config
	formats    map[string]screenstate.Format
	descriptor []byte
}

// NewService builds the service; the descriptor is the one the platform derived from the DDS.
func NewService(d Deps) (*Service, error) {
	formats, err := screenstate.FormatsFromDescriptor(d.Descriptor)
	if err != nil {
		return nil, fmt.Errorf("application: screen descriptor: %w", err)
	}
	for _, n := range []string{"SFLCTL", "SFLREC"} {
		if _, ok := formats[n]; !ok {
			return nil, fmt.Errorf("application: format %s is not in the descriptor", n)
		}
	}
	return &Service{repo: d.Repo, spool: d.Spool, cfg: d.State, formats: formats, descriptor: d.Descriptor}, nil
}

// Descriptor is DescribeScreen's answer, unchanged.
func (s *Service) Descriptor() []byte { return s.descriptor }

// SflctlView is the SFLCTL format as the program writes it.
type SflctlView struct {
	C1Cust                     string
	PageToken                  string
	Ind31, Ind32, Ind33, Ind34 bool // SFLDSP, SFLDSPCTL, SFLCLR, SFLEND
}

// Footer is the DSPFTR format.
type Footer struct{ Items, Freight, Stored cobolnum.Dec }

// LinctlView is the LINCTL format (with the DSPFTR overlay written before it).
type LinctlView struct {
	Order                                cobolnum.Dec
	Customer, CustName                   string
	Ordered, Required, Shipped           cobolnum.Dec // MMDDYY
	Status                               string
	ShipName, ShipAddr, ShipCity, ShipCn string
	ShipVia                              string
	PageToken                            string
	Ind35, Ind36, Ind37, Ind38           bool // SFLDSP, SFLDSPCTL, SFLCLR, SFLEND
	Footer                               Footer
}

// Result is what a key press leaves on screen.
type Result struct {
	Next    string
	Message string // the message line (MSGLIN)
	Msglin  string // MSGLIN as the program holds it (78 characters)
	State   string
	Spooled []domain.SpooledFile
	Sflctl  *SflctlView // when Next is SFLCTL
	Linctl  *LinctlView // when Next is LINCTL

	reloaded bool
}

// SflRow is a SFLREC row.
type SflRow struct {
	Opt      string
	Order    cobolnum.Dec
	Customer string
	CustName string
	Ordered  cobolnum.Dec // MMDDYY
	Status   string
	Total    cobolnum.Dec
}

// SflPage is one page of SFLREC.
type SflPage struct {
	Rows      []SflRow
	NextToken string
	End       bool
	Message   string
}

// LinRow is a LINSFL row.
type LinRow struct {
	Line, Product cobolnum.Dec
	Name          string
	Quantity      cobolnum.Dec
	Price         cobolnum.Dec
	Discount      cobolnum.Dec
	Extended      cobolnum.Dec
}

// LinPage is one page of LINSFL.
type LinPage struct {
	Rows      []LinRow
	NextToken string
	End       bool
	Message   string
}

// Reply is a screen call's answer: the result and, for the subfile rpcs, the page.
type Reply struct {
	Result
	Sfl *SflPage
	Lin *LinPage
}

// RefusedError is a read the display station refused (VALUES): answer it with
// screengrpc.Refused(Refusal, Sealed).
type RefusedError struct {
	Refusal *screenstate.Refusal
	Sealed  string
}

func (e *RefusedError) Error() string { return screenstate.InvalidValueMessage }

// lookups memoizes the reads of one call: one read per distinct key.
type lookups struct {
	repo ports.OrderRepository
	cust map[string]named
	prod map[string]named
}

type named struct {
	name  string
	found bool
}

func newLookups(r ports.OrderRepository) *lookups {
	return &lookups{repo: r, cust: map[string]named{}, prod: map[string]named{}}
}

func (l *lookups) customer(ctx context.Context, c string) (string, bool, error) {
	k := domain.Fit(domain.CustLen, c)
	if v, ok := l.cust[k]; ok {
		return v.name, v.found, nil
	}
	n, f, err := l.repo.CustomerName(ctx, k)
	if err != nil {
		return "", false, err
	}
	l.cust[k] = named{n, f}
	return n, f, nil
}

func (l *lookups) product(ctx context.Context, p cobolnum.Dec) (string, bool, error) {
	k := p.Plain()
	if v, ok := l.prod[k]; ok {
		return v.name, v.found, nil
	}
	n, f, err := l.repo.ProductName(ctx, p)
	if err != nil {
		return "", false, err
	}
	l.prod[k] = named{n, f}
	return n, f, nil
}

func blankFilter(c string) bool { return strings.TrimRight(c, " ") == "" }

func sameChar(a, b string) bool {
	return strings.TrimRight(a, " ") == strings.TrimRight(b, " ")
}

func parseOrd(s string) (cobolnum.Dec, error) {
	d, _, err := domain.PicOrd.ParseDec(s, cobolnum.Truncation)
	return d, err
}

func rtrim(s string) string { return strings.TrimRight(s, " ") }

// cymmdy is subroutine CYMMDY: CYYMMDD (WCYMD 7,0) to MMDDYY (WMDY6 6,0), century
// dropped. MOVE WCYMD to WYMD6 keeps the six right-hand digits (YYMMDD).
func cymmdy(wcymd cobolnum.Dec) (cobolnum.Dec, error) {
	src, err := rpgops.FromDec(wcymd)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	zero, err := rpgops.NewNumeric(6, 0, "0")
	if err != nil {
		return cobolnum.Dec{}, err
	}
	wymd6 := strings.TrimPrefix(rpgops.MoveNN(zero, src, false).String(), "-")
	if len(wymd6) != 6 {
		return cobolnum.Dec{}, errors.New("application: CYMMDY: unexpected field image")
	}
	wy, wm, wd := wymd6[0:2], wymd6[2:4], wymd6[4:6]
	out, err := rpgops.NewNumeric(6, 0, wm+wd+wy) // XMM, XDD, XYY of WMDY6
	if err != nil {
		return cobolnum.Dec{}, err
	}
	return out.Dec()
}

func (s *Service) end() Reply {
	return Reply{Result: Result{Next: NextReturn}}
}

// finish seals the state and fills the result of the screen the program shows next.
func (s *Service) finish(st *state, res *Result, lin *LinctlView) error {
	if lin != nil {
		st.Mode = modeLin
		res.Next, res.Linctl, res.Sflctl = NextLinctl, lin, nil
		res.Message = ""
	} else {
		st.Mode = modeSfl
		st.Pending = nil
		tok, err := s.seal(sflToken{K: kindSfl, Cust: st.SvCust, Off: 0, Seed: st.Seed})
		if err != nil {
			return err
		}
		st.Dev = st.Dev.Wrote("SFLCTL", map[string]string{"c1cust": st.C1Cust})
		res.Next, res.Linctl = NextSflctl, nil
		res.Message = rtrim(st.Msglin)
		res.Sflctl = &SflctlView{C1Cust: rtrim(st.C1Cust), PageToken: tok,
			Ind31: st.HasRows, Ind32: true, Ind33: false, Ind34: true}
	}
	res.Msglin = st.Msglin
	sealed, err := s.seal(st)
	if err != nil {
		return err
	}
	res.State = sealed
	return nil
}

// ---- start of the program ----

// PORT-NOTE: [The LDA filter is read from the first call only] The RPG moves LDCUST (LDA
// positions 1-5) to C1CUST once, before LODSFL. Later calls carry the filter in the sealed
// state and in C1CUST, so the lda field of a later request is not read again.
//
// start is what the program does before the read half of its first EXFMT: MOVEL LDCUST
// C1CUST, EXSR LODSFL, WRITE FMT01 and the write half of EXFMT SFLCTL.
func (s *Service) start(ctx context.Context, lda string) (*state, Result, error) {
	if len([]rune(lda)) > 1024 {
		return nil, Result{}, domain.InvalidArgument(domain.CodeInvalidLDA, "lda is the 1024-character local data area: at most 1024 characters")
	}
	st := newState()
	st.C1Cust = domain.Fit(domain.CustLen, lda) // LDCUST is positions 1-5 of *LDA
	if err := s.lodsfl(ctx, st); err != nil {
		return nil, Result{}, err
	}
	var res Result
	res.reloaded = true
	if err := s.finish(st, &res, nil); err != nil {
		return nil, Result{}, err
	}
	return st, res, nil
}

// lodsfl is subroutine LODSFL. The rows themselves are read again for each page (a page
// token names the load); here it records what the load leaves in the program's fields:
// SVCUST, indicator 31, S1CNAM and the NO ORDERS message.
//
// PORT-NOTE: [The subfile is re-read per page instead of held in server memory] The 5250
// loads at most 999 rows once and pages them from the job's memory. The service is
// stateless, so a page token (filter, first row, S1CNAM seed) re-reads ORDHDR in the same
// order and cuts the page. An order added or changed by another job after the load shows
// on the next page request; the original would show its snapshot.
func (s *Service) lodsfl(ctx context.Context, st *state) error {
	st.Dev = st.Dev.Wrote("SFLREC", nil) // SFLCLR: drops the subfile's changed rows
	st.SvCust = st.C1Cust
	st.Seed = st.S1Cnam
	orders, err := s.repo.ListOrders(ctx, st.C1Cust, blankFilter(st.C1Cust), domain.SflMaxRows)
	if err != nil {
		return err
	}
	_, last, err := s.cnames(ctx, newLookups(s.repo), orders, len(orders), len(orders), st.Seed)
	if err != nil {
		return err
	}
	st.S1Cnam = last
	st.HasRows = len(orders) > 0
	if !st.HasRows {
		st.Msglin = domain.Movel(domain.MsgLen, st.Msglin, "NO ORDERS")
	}
	return nil
}

// cnames is ADDROW's S1CNAM for orders[from:to]. S1CNAM is a static field: MOVEL
// '*UNKNOWN' (no P extender) replaces only its first 8 characters and keeps the rest of
// what the previous row left, so each row depends on the rows before it. The walk starts
// at the last row before from whose customer exists (its name replaces the whole field).
// last is the field after row to-1.
func (s *Service) cnames(ctx context.Context, lk *lookups, orders []domain.OrderHeader, from, to int, seed string) ([]string, string, error) {
	start := 0
	for j := from - 1; j >= 0; j-- {
		_, found, err := lk.customer(ctx, orders[j].Customer)
		if err != nil {
			return nil, "", err
		}
		if found {
			start = j
			break
		}
	}
	prev := domain.Fit(domain.CnamLen, seed)
	out := make([]string, 0, max(to-from, 0))
	for i := start; i < to; i++ {
		name, found, err := lk.customer(ctx, orders[i].Customer)
		if err != nil {
			return nil, "", err
		}
		if found {
			prev = domain.Movel(domain.CnamLen, prev, domain.Fit(40, name))
		} else {
			prev = domain.Movel(domain.CnamLen, prev, "*UNKNOWN")
		}
		if i >= from {
			out = append(out, prev)
		}
	}
	return out, prev, nil
}

// sflPage reads the page a SFLREC token names, cut as the program loaded it.
func (s *Service) sflPage(ctx context.Context, tok sflToken) (SflPage, error) {
	orders, err := s.repo.ListOrders(ctx, tok.Cust, blankFilter(tok.Cust), domain.SflMaxRows)
	if err != nil {
		return SflPage{}, err
	}
	count, off := len(orders), tok.Off
	var pg SflPage
	if count > 0 && off >= count {
		off = ((count - 1) / domain.SflPageSize) * domain.SflPageSize
		pg.Message = RollMessage
	}
	if count == 0 {
		off = 0
	}
	end := min(off+domain.SflPageSize, count)
	lk := newLookups(s.repo)
	names, _, err := s.cnames(ctx, lk, orders, off, end, tok.Seed)
	if err != nil {
		return SflPage{}, err
	}
	for i := off; i < end; i++ {
		h := orders[i]
		odat, err := cymmdy(h.Ordered)
		if err != nil {
			return SflPage{}, err
		}
		pg.Rows = append(pg.Rows, SflRow{Order: h.Order, Customer: domain.Fit(domain.CustLen, h.Customer),
			CustName: names[i-off], Ordered: odat, Status: domain.Fit(1, h.Status), Total: h.Total})
	}
	pg.End = end >= count
	if !pg.End {
		next, err := s.seal(sflToken{K: kindSfl, Cust: tok.Cust, Off: end, Seed: tok.Seed})
		if err != nil {
			return SflPage{}, err
		}
		pg.NextToken = next
	}
	return pg, nil
}

func sflRowMap(r SflRow) map[string]string {
	return map[string]string{"s1opt": r.Opt, "s1ord": r.Order.Plain(), "s1cust": r.Customer, "s1cnam": r.CustName,
		"s1odat": r.Ordered.Plain(), "s1stat": r.Status, "s1totl": r.Total.Plain()}
}

func toPending(rows []map[string]string) []pending {
	out := make([]pending, 0, len(rows))
	for _, m := range rows {
		out = append(out, pending{Opt: strings.TrimSpace(m["s1opt"]), Ord: m["s1ord"], Cnam: m["s1cnam"]})
	}
	return out
}

func (s *Service) refused(st *state, r *screenstate.Refusal) error {
	st.Dev = r.Device
	sealed, err := s.seal(st)
	if err != nil {
		return err
	}
	return &RefusedError{Refusal: r, Sealed: sealed}
}

// ---- the mainline after EXFMT SFLCTL ----

// afterSflctl runs the calculations that follow EXFMT SFLCTL for key: MOVE *BLANKS
// MSGLIN, CF03 and CF12 end the program, CF05 or a changed C1CUST reload, else PRCOPT.
func (s *Service) afterSflctl(ctx context.Context, st *state, key Key) (Reply, error) {
	st.Msglin = domain.Fit(domain.MsgLen, "")
	var rep Reply
	switch {
	case key == KeyCF03 || key == KeyCF12: // indicators 03 and 12: GOTO ENDPGM, SETON LR
		return s.end(), nil
	case key == KeyCF05: // indicator 05: EXSR LODSFL, GOTO MAIN
		if err := s.lodsfl(ctx, st); err != nil {
			return Reply{}, err
		}
		rep.reloaded = true
	case !sameChar(st.C1Cust, st.SvCust):
		if err := s.lodsfl(ctx, st); err != nil {
			return Reply{}, err
		}
		rep.reloaded = true
	default:
		dev, rows := st.Dev.ChangedRows("SFLREC") // READC SFLREC
		st.Dev = dev
		lin, err := s.prcopt(ctx, st, toPending(rows), &rep.Result)
		if err != nil {
			return Reply{}, err
		}
		if lin != nil {
			return rep, s.finish(st, &rep.Result, lin)
		}
	}
	return rep, s.finish(st, &rep.Result, nil)
}

// afterLinctl is the end of DSPORD (any key on LINCTL is Enter: the program tests none):
// the READC loop of PRCOPT goes on with the rows it had not read yet.
func (s *Service) afterLinctl(ctx context.Context, st *state) (Reply, error) {
	var rep Reply
	rows := st.Pending
	st.Pending = nil
	lin, err := s.prcopt(ctx, st, rows, &rep.Result)
	if err != nil {
		return Reply{}, err
	}
	return rep, s.finish(st, &rep.Result, lin)
}

// prcopt is subroutine PRCOPT over the changed rows (READC). It returns the LINCTL
// screen when a row's option 5 shows an order: the rows after it stay pending until the
// user answers that screen.
func (s *Service) prcopt(ctx context.Context, st *state, rows []pending, res *Result) (*LinctlView, error) {
	for i, r := range rows {
		word, err := parseOrd(r.Ord)
		if err != nil {
			return nil, fmt.Errorf("application: PRCOPT: row order number: %w", err)
		}
		st.S1Cnam = domain.Fit(domain.CnamLen, r.Cnam) // READC loads the record into S1CNAM
		switch r.Opt {
		case "4":
			err = s.canord(ctx, st, word)
		case "5":
			var lin *LinctlView
			lin, err = s.dspord(ctx, st, word, r.Cnam)
			if err == nil && lin != nil {
				st.Pending = append([]pending(nil), rows[i+1:]...)
				return lin, nil
			}
		case "6":
			err = s.prtord(ctx, st, word, res)
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, nil
}

// canord is CANORD (TPK06): cancel unless shipped; stock is not put back.
func (s *Service) canord(ctx context.Context, st *state, word cobolnum.Dec) error {
	r, err := s.repo.CancelOrder(ctx, word)
	if err != nil {
		return err
	}
	switch r {
	case domain.CancelNotFound:
		st.Msglin = domain.Movel(domain.MsgLen, st.Msglin, "NOT FOUND")
	case domain.CancelShipped:
		st.Msglin = domain.Fit(domain.MsgLen, "Shipped orders cannot be cancelled") // EVAL
	case domain.CancelDone:
		st.Msglin = domain.Movel(domain.MsgLen, st.Msglin, "CANCELLED")
	}
	return nil
}

// prtord is PRTORD: CALL 'NW620C' PARM WORD, then MOVEL 'PRINTED' MSGLIN.
//
// PORT-NOTE: [The screen says PRINTED even when nothing was printed] The CL program
// NW620C monitors CPF0000 around CALL NW620R and DLTOVR, so any failure of the print
// (order not found, no company name area, no output directory, a write error) is
// swallowed and the program still shows PRINTED. The port does the same: the failure is
// logged without business data, spooled stays empty and the message is unchanged.
func (s *Service) prtord(ctx context.Context, st *state, word cobolnum.Dec, res *Result) error {
	sp, err := s.printInvoice(ctx, word)
	switch {
	case err != nil && ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		applog.Warningf("NW620C: the print failed and CPF0000 is monitored: %T", err)
	case sp != nil:
		res.Spooled = append(res.Spooled, *sp)
	}
	st.Msglin = domain.Movel(domain.MsgLen, st.Msglin, "PRINTED")
	return nil
}

// printInvoice is NW620R: IN COMPNM first, then CHAIN ORDHDR. An order that is not found
// prints nothing (SETON LR, RETURN with the printer file never written: no spooled file).
func (s *Service) printInvoice(ctx context.Context, word cobolnum.Dec) (*domain.SpooledFile, error) {
	company, err := s.repo.CompanyName(ctx)
	if err != nil {
		return nil, err
	}
	h, found, err := s.repo.GetOrder(ctx, word)
	if err != nil || !found {
		return nil, err
	}
	lk := newLookups(s.repo)
	cname, cfound, err := lk.customer(ctx, h.Customer)
	if err != nil {
		return nil, err
	}
	if !cfound {
		cname = ""
	}
	lines, err := s.repo.OrderLines(ctx, word)
	if err != nil {
		return nil, err
	}
	in := invoice.Input{Company: company, Header: h, CustomerName: cname}
	for _, l := range lines {
		pn, pfound, err := lk.product(ctx, l.Product)
		if err != nil {
			return nil, err
		}
		if !pfound {
			pn = ""
		}
		in.Lines = append(in.Lines, invoice.Line{OrderLine: l, ProductName: pn})
	}
	doc, err := invoice.Render(in)
	if err != nil {
		return nil, err
	}
	if doc.Records == 0 {
		return nil, nil
	}
	if _, err := s.spool.Write(ctx, invoice.Splfname, word.Plain(), doc.Text); err != nil {
		return nil, err
	}
	return &domain.SpooledFile{Program: invoice.Program, Splfname: invoice.Splfname, Records: doc.Records}, nil
}

// detailRows is the READE loop of DSPORD over ORDDTL. L1NAME is a static field: MOVEL
// '*DELETED' (no P extender) keeps the tail of the previous line's name, and the field
// carries from one DSPORD to the next, so the loop starts from startL1.
func (s *Service) detailRows(ctx context.Context, lk *lookups, lines []domain.OrderLine, startL1 string) ([]LinRow, cobolnum.Dec, string, error) {
	l1 := domain.Fit(domain.NameLen, startL1)
	tot := domain.PicMoney.Zero() // Z-ADD 0 D1TOT
	one := cobolnum.MustNum("1")
	rows := make([]LinRow, 0, len(lines))
	for _, ln := range lines {
		name, found, err := lk.product(ctx, ln.Product)
		if err != nil {
			return nil, cobolnum.Dec{}, "", err
		}
		if found {
			l1 = domain.Movel(domain.NameLen, l1, domain.Fit(40, name))
		} else {
			l1 = domain.Movel(domain.NameLen, l1, "*DELETED")
		}
		// RECALCULATE EXTENDED PRICE (NO ROUNDING)
		wgrs, err := rpgops.Mult(domain.PicMoney, ln.Price.Num(), ln.Quantity.Num(), false)
		if err != nil {
			return nil, cobolnum.Dec{}, "", err
		}
		wpct, err := rpgops.Sub(domain.PicPct, one, ln.Discount.Num(), false)
		if err != nil {
			return nil, cobolnum.Dec{}, "", err
		}
		ext, err := rpgops.Mult(domain.PicMoney, wgrs.Num(), wpct.Num(), false)
		if err != nil {
			return nil, cobolnum.Dec{}, "", err
		}
		sum, err := rpgops.Add(domain.PicMoney, tot.Num(), ext.Num(), false)
		if err != nil {
			return nil, cobolnum.Dec{}, "", err
		}
		tot = sum.Dec
		rows = append(rows, LinRow{Line: ln.Line, Product: ln.Product, Name: l1, Quantity: ln.Quantity,
			Price: ln.Price, Discount: ln.Discount, Extended: ext.Dec})
	}
	return rows, tot, l1, nil
}

// dspord is DSPORD: the header, the lines with the extended price recalculated, DSPFTR
// and EXFMT LINCTL. It returns nil when the order is not found (message NOT FOUND).
func (s *Service) dspord(ctx context.Context, st *state, word cobolnum.Dec, cnam string) (*LinctlView, error) {
	h, found, err := s.repo.GetOrder(ctx, word)
	if err != nil {
		return nil, err
	}
	if !found {
		st.Msglin = domain.Movel(domain.MsgLen, st.Msglin, "NOT FOUND")
		return nil, nil
	}
	lines, err := s.repo.OrderLines(ctx, word)
	if err != nil {
		return nil, err
	}
	startL1 := st.L1Name
	rows, tot, endL1, err := s.detailRows(ctx, newLookups(s.repo), lines, startL1)
	if err != nil {
		return nil, err
	}
	st.L1Name = endL1
	v := &LinctlView{Order: h.Order, Customer: domain.Fit(domain.CustLen, h.Customer),
		// MOVEL S1CNAM (20) D1CNAM (40): positions 21-40 of D1CNAM are never written, blank.
		CustName: domain.Fit(40, cnam), Status: domain.Fit(1, h.Status),
		ShipName: domain.Fit(40, h.ShipName), ShipAddr: domain.Fit(60, h.ShipAddr),
		ShipCity: domain.Fit(15, h.ShipCity), ShipCn: domain.Fit(15, h.ShipCnty), ShipVia: domain.Fit(1, h.ShipVia),
		Footer: Footer{Items: tot, Freight: h.Freight, Stored: h.Total}}
	if v.Ordered, err = cymmdy(h.Ordered); err != nil {
		return nil, err
	}
	if v.Required, err = cymmdy(h.Required); err != nil {
		return nil, err
	}
	if v.Shipped, err = cymmdy(h.Shipped); err != nil {
		return nil, err
	}
	v.Ind35, v.Ind36, v.Ind37, v.Ind38 = len(rows) > 0, true, false, true
	if v.PageToken, err = s.seal(linToken{K: kindLin, Ord: word.Plain(), Off: 0, L1: startL1}); err != nil {
		return nil, err
	}
	return v, nil
}

// linPage reads the page of LINSFL a token names.
func (s *Service) linPage(ctx context.Context, tok linToken) (LinPage, error) {
	ord, err := parseOrd(tok.Ord)
	if err != nil {
		return LinPage{}, domain.InvalidArgument(domain.CodeInvalidToken, "page_token names no order number")
	}
	lines, err := s.repo.OrderLines(ctx, ord)
	if err != nil {
		return LinPage{}, err
	}
	rows, _, _, err := s.detailRows(ctx, newLookups(s.repo), lines, tok.L1)
	if err != nil {
		return LinPage{}, err
	}
	count, off := len(rows), tok.Off
	var pg LinPage
	if count > 0 && off >= count {
		off = ((count - 1) / domain.LinPageSize) * domain.LinPageSize
		pg.Message = RollMessage
	}
	if count == 0 {
		off = 0
	}
	end := min(off+domain.LinPageSize, count)
	pg.Rows = rows[off:end]
	pg.End = end >= count
	if !pg.End {
		if pg.NextToken, err = s.seal(linToken{K: kindLin, Ord: tok.Ord, Off: end, L1: tok.L1}); err != nil {
			return LinPage{}, err
		}
	}
	return pg, nil
}

// ---- the rpcs ----

func validCust(v string) (string, error) {
	if len([]rune(v)) > domain.CustLen {
		return "", domain.InvalidArgument(domain.CodeFieldTooLong, "C1CUST is 5 characters: at most 5")
	}
	return v, nil
}

// Fmt01 is the FMT01 format, which the program only writes: its call is the program's
// start (an empty screen_state); the user's keys go to SFLCTL.
func (s *Service) Fmt01(ctx context.Context, lda, raw string) (Reply, error) {
	_, empty, err := s.open(raw)
	if err != nil {
		return Reply{}, err
	}
	if !empty {
		return Reply{}, domain.FailedPrecondition(domain.CodeNotOnScreen, "FMT01 is only written by the program: send the key on SFLCTL")
	}
	_, res, err := s.start(ctx, lda)
	return Reply{Result: res}, err
}

// SflctlIn is the SFLCTL request.
type SflctlIn struct {
	Key    Key
	C1Cust string
	Lda    string
	State  string
}

// Sflctl is the user's key on SFLCTL (EXFMT SFLCTL returns).
func (s *Service) Sflctl(ctx context.Context, in SflctlIn) (Reply, error) {
	st, empty, err := s.open(in.State)
	if err != nil {
		return Reply{}, err
	}
	if empty {
		_, res, err := s.start(ctx, in.Lda)
		return Reply{Result: res}, err
	}
	if st.Mode != modeSfl {
		return Reply{}, domain.FailedPrecondition(domain.CodeNotOnScreen, "the order display is on screen: send the key on LINCTL")
	}
	c1, err := validCust(in.C1Cust)
	if err != nil {
		return Reply{}, err
	}
	dev, input, err := st.Dev.Receive(s.formats["SFLCTL"], in.Key.device(), map[string]string{"c1cust": c1})
	st.Dev = dev
	var ref *screenstate.Refusal
	if errors.As(err, &ref) {
		return Reply{}, s.refused(st, ref)
	}
	if err != nil {
		return Reply{}, err
	}
	st.C1Cust = domain.Fit(domain.CustLen, input["c1cust"])
	return s.afterSflctl(ctx, st, in.Key)
}

// SflrecIn is the SFLREC request: the page's rows as the user left them.
type SflrecIn struct {
	Key       Key
	PageToken string
	Options   []string // S1OPT of each row of the page, in page order; empty: no row sent
	Lda       string
	State     string
}

// Sflrec is a page request or the user's key with the subfile rows.
func (s *Service) Sflrec(ctx context.Context, in SflrecIn) (Reply, error) {
	st, empty, err := s.open(in.State)
	if err != nil {
		return Reply{}, err
	}
	if empty {
		st, res, err := s.start(ctx, in.Lda)
		if err != nil {
			return Reply{}, err
		}
		rep := Reply{Result: res}
		return rep, s.attachSfl(ctx, st, &rep, nil)
	}
	if st.Mode != modeSfl {
		return Reply{}, domain.FailedPrecondition(domain.CodeNotOnScreen, "the order display is on screen: send the key on LINCTL")
	}
	tok, err := s.openSflToken(in.PageToken)
	if err != nil {
		return Reply{}, err
	}
	for _, o := range in.Options {
		if len([]rune(o)) > 1 {
			return Reply{}, domain.InvalidArgument(domain.CodeFieldTooLong, "S1OPT is 1 character: at most 1")
		}
	}
	written, err := s.sflPage(ctx, tok)
	if err != nil {
		return Reply{}, err
	}
	var wmaps, smaps []map[string]string
	if n := len(in.Options); n != 0 {
		if n != len(written.Rows) {
			return Reply{}, domain.InvalidArgument(domain.CodeInvalidRows, fmt.Sprintf("rows must be the %d rows of the page (or none), got %d", len(written.Rows), n))
		}
		for i, r := range written.Rows {
			wmaps = append(wmaps, sflRowMap(r))
			smaps = append(smaps, map[string]string{"s1opt": in.Options[i]})
		}
	}
	dev, err := st.Dev.ReceiveRows(s.formats["SFLREC"], in.Key.device(), wmaps, smaps)
	st.Dev = dev
	var ref *screenstate.Refusal
	if errors.As(err, &ref) {
		return Reply{}, s.refused(st, ref)
	}
	if err != nil {
		return Reply{}, err
	}
	rep, err := s.afterSflctl(ctx, st, in.Key)
	if err != nil {
		return Reply{}, err
	}
	return rep, s.attachSfl(ctx, st, &rep, &tok)
}

// attachSfl adds the page of SFLREC to a reply that ends on SFLCTL: the page of the
// request, or the first page after a reload.
// PORT-NOTE: [The page shown after the options were run is the page of the request] The
// 5250 redisplays SFLCTL with no SFLRCDNBR; which page it shows is unverified, so the
// port keeps the user on the page they acted on (the first page after a reload).
func (s *Service) attachSfl(ctx context.Context, st *state, rep *Reply, tok *sflToken) error {
	if rep.Next != NextSflctl {
		return nil
	}
	use := sflToken{K: kindSfl, Cust: st.SvCust, Off: 0, Seed: st.Seed}
	if tok != nil && !rep.reloaded {
		use = *tok
	}
	pg, err := s.sflPage(ctx, use)
	if err != nil {
		return err
	}
	rep.Sfl = &pg
	if rep.Message == "" {
		rep.Message = pg.Message
	}
	return nil
}

func (s *Service) linOnScreen(raw string) (*state, bool, error) {
	st, empty, err := s.open(raw)
	if err != nil || empty {
		return nil, empty, err
	}
	if st.Mode != modeLin {
		return nil, false, domain.FailedPrecondition(domain.CodeNotOnScreen, "the order display is not on screen: send the key on SFLCTL")
	}
	return st, false, nil
}

func linKey(k Key) error {
	if k == KeyCF05 {
		return domain.InvalidArgument(domain.CodeInvalidKey, "CF05 is not active on LINCTL")
	}
	return nil
}

// Linctl is the user's key on LINCTL (EXFMT LINCTL returns; the program tests no key).
func (s *Service) Linctl(ctx context.Context, key Key, lda, raw string) (Reply, error) {
	st, empty, err := s.linOnScreen(raw)
	if err != nil {
		return Reply{}, err
	}
	if empty {
		_, res, err := s.start(ctx, lda)
		return Reply{Result: res}, err
	}
	if err := linKey(key); err != nil {
		return Reply{}, err
	}
	return s.afterLinctl(ctx, st)
}

// Dspftr is the DSPFTR overlay: it is written together with LINCTL, so a key on it is
// the key on LINCTL.
func (s *Service) Dspftr(ctx context.Context, key Key, lda, raw string) (Reply, error) {
	return s.Linctl(ctx, key, lda, raw)
}

// LinsflIn is the LINSFL request.
type LinsflIn struct {
	Key       Key
	PageToken string
	Lda       string
	State     string
}

// Linsfl is a page request on LINSFL (Enter), or a command key, which the program treats
// as Enter on LINCTL.
func (s *Service) Linsfl(ctx context.Context, in LinsflIn) (Reply, error) {
	st, empty, err := s.linOnScreen(in.State)
	if err != nil {
		return Reply{}, err
	}
	if empty {
		_, res, err := s.start(ctx, in.Lda)
		return Reply{Result: res}, err
	}
	if err := linKey(in.Key); err != nil {
		return Reply{}, err
	}
	tok, err := s.openLinToken(in.PageToken)
	if err != nil {
		return Reply{}, err
	}
	if in.Key == KeyEnter { // a page request: nothing the program does
		pg, err := s.linPage(ctx, tok)
		if err != nil {
			return Reply{}, err
		}
		return Reply{Result: Result{Next: NextLinctl, State: in.State, Msglin: st.Msglin, Message: pg.Message}, Lin: &pg}, nil
	}
	rep, err := s.afterLinctl(ctx, st)
	if err != nil {
		return Reply{}, err
	}
	if rep.Next == NextLinctl && rep.Linctl != nil {
		nt, err := s.openLinToken(rep.Linctl.PageToken)
		if err != nil {
			return Reply{}, err
		}
		pg, err := s.linPage(ctx, nt)
		if err != nil {
			return Reply{}, err
		}
		rep.Lin = &pg
	}
	return rep, nil
}

// Atoi64 converts the plain text of an integer field (digits only) to int64.
func Atoi64(d cobolnum.Dec) (int64, error) {
	return strconv.ParseInt(d.Plain(), 10, 64)
}

// Ping is the readiness probe of the datastore.
func (s *Service) Ping(ctx context.Context) error { return s.repo.Ping(ctx) }
