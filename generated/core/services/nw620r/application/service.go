// Package application ports NW620R: print the invoice of one order.
package application

import (
	"context"
	"errors"
	"strconv"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw620r/domain"
	"milton_prism/core/services/nw620r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/rpgops"
)

// Service is the invoice use case.
type Service struct {
	company   ports.CompanyName
	orders    ports.Orders
	customers ports.Customers
	products  ports.Products
	output    ports.InvoiceOutput
}

// NewService builds the use case over its ports.
func NewService(company ports.CompanyName, orders ports.Orders, customers ports.Customers, products ports.Products, output ports.InvoiceOutput) *Service {
	return &Service{company: company, orders: orders, customers: customers, products: products, output: output}
}

// Result is the outcome of a call.
type Result struct {
	Status string
	Order  int32
}

// The pictures of the program's work fields (RPG D/C specs).
var (
	picOrder = mustPic(7, 0) // PORD
	picWCYY  = mustPic(3, 0)
	picWMMDD = mustPic(4, 0)
	picWYY   = mustPic(2, 0)
	picWDATE = mustPic(6, 0)
	picWPCT  = mustPic(5, 4)
	picWNET  = mustPic(9, 2)
	picWEXT  = mustPic(11, 2)
	picWSUB  = mustPic(11, 2)
	picWTOT  = mustPic(11, 2)
	picPage  = mustPic(4, 0) // PAGE
)

func mustPic(digits, scale int) cobolnum.Pic {
	p, err := rpgops.NewPic(digits, scale)
	if err != nil {
		panic(err)
	}
	return p
}

func num(s string) cobolnum.Num {
	n, err := cobolnum.ParseNum(s)
	if err != nil {
		panic(err)
	}
	return n
}

// PORT-NOTE: [Edit codes of the O-spec follow the %EDITC table] The O-spec edit codes Z, 1, 3 and Y are rendered with rpgops.EditC; they were measured for %EDITC only and are assumed equal for output specs (ILE RPG Reference), until a replay compares the printed report.
// PORT-NOTE: [LR is set at both exits of the program] The source sets LR on when the order is missing and after the totals; a stateless call has nothing to keep, so the port simply returns.
// PORT-GAP: [Non-ASCII text cannot be printed] rpgops.Char holds single-byte ASCII only, so a stored name with an accented letter fails the call with an internal error instead of printing it.
// PrintInvoice is the mainline of NW620R. The calculations run in the source's order:
// IN COMPNM, CHAIN ORDHDR, CHAIN CUSMST, the date conversion, the header, then one pass
// per order line.
func (s *Service) PrintInvoice(ctx context.Context, pord int32) (Result, error) {
	if pord < 1 || pord > domain.MaxOrder {
		return Result{}, domain.ErrOrderOutOfRange()
	}
	order, _, err := picOrder.ParseDec(strconv.Itoa(int(pord)), cobolnum.Truncation)
	if err != nil {
		return Result{}, domain.ErrData(err)
	}

	// IN COMPNM (qrpglesrc/nw620r.rpgle:25).
	company, err := s.company.CompanyName(ctx)
	if err != nil {
		return Result{}, storeError(err)
	}

	// CHAIN ORDHDR (:27). Not found: SETON LR, RETURN with nothing printed (:28-:30).
	hdr, found, err := s.orders.Header(ctx, order)
	if err != nil {
		return Result{}, storeError(err)
	}
	if !found {
		return Result{Status: domain.StatusOrderNotFound, Order: pord}, nil
	}

	// CHAIN CUSMST (:32); not found: MOVE *BLANKS CMNAME (:33).
	cmname, found, err := s.customers.CustomerName(ctx, hdr.Customer)
	if err != nil {
		return Result{}, storeError(err)
	}
	if !found {
		blank, cerr := rpgops.NewChar(domain.CustomerNameLn, "")
		if cerr != nil {
			return Result{}, domain.ErrData(cerr)
		}
		cmname = rpgops.MoveCC(cmname, blank, false)
	}

	wdate, err := invoiceDate(hdr.OrderDate)
	if err != nil {
		return Result{}, domain.ErrData(err)
	}

	var spool domain.Spool
	l := layout{company: company, header: hdr, customerName: cmname, date: wdate}
	if err := printHeader(&spool, l); err != nil { // EXCPT HEADR (:46)
		return Result{}, domain.ErrData(err)
	}

	wsub, _, err := picWSUB.ParseDec("0", cobolnum.Truncation) // Z-ADD 0 WSUB
	if err != nil {
		return Result{}, domain.ErrData(err)
	}
	lines, err := s.orders.Lines(ctx, order)
	if err != nil {
		return Result{}, storeError(err)
	}
	// CHAIN PRDMST once per distinct product of the call.
	names := map[string]rpgops.Char{}
	for _, ln := range lines {
		if spool.Overflow() { // IF *INOF = *ON (:50)
			if err := printHeader(&spool, l); err != nil {
				return Result{}, domain.ErrData(err)
			}
			spool.SetOverflowOff() // SETOFF OF (:52)
		}
		key := ln.Product.Plain()
		pmname, ok := names[key]
		if !ok {
			name, pfound, perr := s.products.ProductName(ctx, ln.Product)
			if perr != nil {
				return Result{}, storeError(perr)
			}
			if !pfound { // MOVE *BLANKS PMNAME (:55)
				blank, cerr := rpgops.NewChar(domain.ProductNameLen, "")
				if cerr != nil {
					return Result{}, domain.ErrData(cerr)
				}
				name = rpgops.MoveCC(name, blank, false)
			}
			names[key] = name
			pmname = name
		}
		wext, err := lineExtension(ln)
		if err != nil {
			return Result{}, domain.ErrData(err)
		}
		r, err := rpgops.Add(picWSUB, wsub.Num(), wext.Num(), false) // ADD WEXT WSUB
		if err != nil {
			return Result{}, domain.ErrData(err)
		}
		wsub = r.Dec
		if err := spool.Print(detlSpacing, l.detl(ln, pmname, wext)); err != nil {
			return Result{}, domain.ErrData(err)
		}
	}

	// WTOT = WSUB + OHFRT (:65), then the TOTL lines.
	rt, err := rpgops.Add(picWTOT, wsub.Num(), hdr.Freight.Num(), false)
	if err != nil {
		return Result{}, domain.ErrData(err)
	}
	if err := printTotals(&spool, l, wsub, rt.Dec); err != nil {
		return Result{}, domain.ErrData(err)
	}

	doc, err := spool.Bytes()
	if err != nil {
		return Result{}, domain.ErrData(err)
	}
	if err := s.output.Write(ctx, order, doc); err != nil {
		return Result{}, outputError(err)
	}
	return Result{Status: domain.StatusPrinted, Order: pord}, nil
}

// invoiceDate converts OHODAT (CYYMMDD) to WDATE (MMDDYY): WCYY = OHODAT DIV 10000,
// WMMDD = MVR, WYY = WCYY - 100 when WCYY >= 100, WDATE = WMMDD * 100 + WYY.
func invoiceDate(ohodat cobolnum.Dec) (cobolnum.Dec, error) {
	wcyy, rem, err := rpgops.Div(picWCYY, ohodat.Num(), num("10000"), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	wmmdd, err := rpgops.Mvr(picWMMDD, rem)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	var wyy rpgops.Result
	if wcyy.Cmp(mustDec(picWCYY, "100")) >= 0 {
		wyy, err = rpgops.Sub(picWYY, wcyy.Num(), num("100"), false)
	} else {
		wyy, err = rpgops.ZAdd(picWYY, wcyy.Num(), false)
	}
	if err != nil {
		return cobolnum.Dec{}, err
	}
	wdate, err := rpgops.Mult(picWDATE, wmmdd.Num(), num("100"), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	sum, err := rpgops.Add(picWDATE, wdate.Num(), wyy.Num(), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	return sum.Dec, nil
}

func mustDec(p cobolnum.Pic, s string) cobolnum.Dec {
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		panic(err)
	}
	return d
}

// lineExtension is WPCT = 1 - ODDISC, WNET = ODPRIC * WPCT (H), WEXT = WNET * ODQTY:
// the net price is rounded first, then multiplied by the quantity.
func lineExtension(ln domain.OrderLine) (cobolnum.Dec, error) {
	wpct, err := rpgops.Sub(picWPCT, num("1"), ln.Discount.Num(), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	wnet, err := rpgops.Mult(picWNET, ln.Price.Num(), wpct.Num(), true)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	wext, err := rpgops.Mult(picWEXT, wnet.Num(), ln.Quantity.Num(), false)
	if err != nil {
		return cobolnum.Dec{}, err
	}
	return wext.Dec, nil
}

func storeError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var de *domainerr.Error
	if errors.As(err, &de) && de.Kind != domainerr.Internal {
		return err
	}
	return domain.ErrStore(err)
}

func outputError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var de *domainerr.Error
	if errors.As(err, &de) && de.Kind != domainerr.Internal {
		return err
	}
	return domain.ErrOutput(err)
}
