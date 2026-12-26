package application_test

import (
	"context"
	"errors"
	"testing"

	"milton_prism/core/services/nw600r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/screenstate"
)

func TestStart_ShowsHeaderWithNewOrderFields(t *testing.T) {
	svc, _, _ := newService(t)
	res, err := svc.Start()
	if err != nil {
		t.Fatal(err)
	}
	o := res.Order
	if res.Next != domain.FormatHeader || res.State.Screen != domain.FormatHeader {
		t.Fatalf("next %q", res.Next)
	}
	// UDATE 25 Dec 2026 is 122526 in MMDDYY; ship via defaults to 1; print defaults to N.
	if o.H1Odat != "122526" || o.H1Shpv != "1" || o.L0Prt != "N" || o.H1Ord != "0" || o.H1Emp != "0" {
		t.Fatalf("new order fields: %+v", o)
	}
	if res.State.Device.Written[domain.FormatHeader]["h1odat"] != "122526" {
		t.Fatal("the written screen is not recorded for the display station")
	}
}

func TestHeader_DateIsMMDDYYAcrossCenturyBoundary(t *testing.T) {
	svc, repo, _ := newService(t)
	// YY 39 is 2039 and YY 40 is 1940 (CVTCYM window), at the limits of the window.
	for _, c := range []struct{ mdy, cymd string }{{"123139", "1391231"}, {"010140", "400101"}, {"010100", "1000101"}, {"122599", "991225"}} {
		repo.headers, repo.lines = nil, nil
		res := toLines(t, svc, map[string]string{"h1odat": c.mdy})
		res, err := svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(map[string]string{"lprd01": "100"}))
		if err != nil {
			t.Fatal(err)
		}
		if len(repo.headers) != 1 || repo.headers[0].OrderDate.Plain() != c.cymd {
			t.Fatalf("%s: OHODAT %v, want %s", c.mdy, repo.headers, c.cymd)
		}
		_ = res
	}
}

func TestHeader_ErrorsStopAtTheFirst(t *testing.T) {
	svc, _, _ := newService(t)
	cases := []struct {
		name  string
		in    map[string]string
		msg   string
		ind   func(domain.Order) bool
		ind50 bool
	}{
		{"customer", map[string]string{"h1cust": "NOPE"}, "CUSTOMER?", func(o domain.Order) bool { return o.CustomerError }, true},
		{"employee", map[string]string{"h1emp": "99"}, "EMPLOYEE?", func(o domain.Order) bool { return o.EmployeeError }, true},
		{"order date zero", map[string]string{"h1odat": "0"}, "ORDER DATE?", func(o domain.Order) bool { return o.OrderDateError }, true},
		{"order date month 13", map[string]string{"h1odat": "133126"}, "ORDER DATE?", func(o domain.Order) bool { return o.OrderDateError }, true},
		{"order date feb 29 of 2001", map[string]string{"h1odat": "22901"}, "ORDER DATE?", func(o domain.Order) bool { return o.OrderDateError }, true},
		{"required date day 32", map[string]string{"h1rdat": "123226"}, "REQ DATE?", func(o domain.Order) bool { return o.RequiredDateError }, true},
		{"ship via", map[string]string{"h1shpv": "9"}, "SHIP VIA?", func(o domain.Order) bool { return o.ShipViaError }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st, _ := svc.Start()
			res, err := svc.Header(context.Background(), st.State, domain.KeyEnter, hdr(c.in))
			if err != nil {
				t.Fatal(err)
			}
			if res.Next != domain.FormatHeader || !res.Order.EditError || !c.ind(res.Order) || res.Order.H1Msg != c.msg {
				t.Fatalf("next %q msg %q order %+v", res.Next, res.Order.H1Msg, res.Order)
			}
			// The screen shown carries the message, and the next key clears it again.
			if res.Message() != c.msg {
				t.Fatal("message line")
			}
		})
	}
}

func TestHeader_LeapDayAndZeroRequiredDateAreAccepted(t *testing.T) {
	svc, _, _ := newService(t)
	res := toLines(t, svc, map[string]string{"h1odat": "22900", "h1rdat": "0"}) // 29 Feb 2000
	if res.Order.EditError {
		t.Fatal("edit error")
	}
}

func TestHeader_DefaultShipToFromCustomerOnlyWhenBlank(t *testing.T) {
	svc, _, _ := newService(t)
	res := toLines(t, svc, nil)
	o := res.Order
	if o.H1Snam != "Acme Corp" || o.H1Sadr != "1 Main St" || o.H1Scty != "Springfield" || o.H1Spst != "62701" || o.H1Scnt != "USA" {
		t.Fatalf("ship to %+v", o)
	}
	if o.H1Cnam != "Acme Corp" || o.H1Enam != "Anna Smith" || o.H1Shpn != "Speedy Express" {
		t.Fatalf("names %q %q %q", o.H1Cnam, o.H1Enam, o.H1Shpn)
	}
	if o.L0Cust != "ACME" || o.L0Cnam != "Acme Corp" || o.L0Frt != "5.00" {
		t.Fatalf("lines header %q %q %q", o.L0Cust, o.L0Cnam, o.L0Frt)
	}
	res = toLines(t, svc, map[string]string{"h1snam": "Other Co"})
	if res.Order.H1Snam != "Other Co" || res.Order.H1Sadr != "" {
		t.Fatalf("a typed ship-to name keeps the screen's values: %+v", res.Order)
	}
}

func TestHeader_MovelKeepsTheTailOfALongerEarlierName(t *testing.T) {
	// MOVEL EMFNAM H1ENAM does not clear H1ENAM: the earlier name's tail survives.
	svc, repo, _ := newService(t)
	repo.employees["8"] = domain.Employee{First: "Johnathan", Last: "Bridgewater"}
	res := toLines(t, svc, map[string]string{"h1emp": "8"})
	if res.Order.H1Enam != "Johnathan Bridgewater" {
		t.Fatalf("first %q", res.Order.H1Enam)
	}
	st := res.State
	st.Order.H1Msg = ""
	st.Screen = domain.FormatHeader // the user pressed F12 and came back
	res2, err := svc.Header(context.Background(), st, domain.KeyEnter, hdr(map[string]string{"h1emp": "7"}))
	if err != nil {
		t.Fatal(err)
	}
	// "Anna      " replaces the first 10 characters; positions 11 to 21 keep "Bridgewater"
	// ("Johnathan " is 10 characters), then CAT appends the last name after one blank.
	if got := res2.Order.H1Enam; got != "Anna      Bridgewater Smith" {
		t.Fatalf("H1ENAM %q", got)
	}
}

func TestHeader_KeysEndOrPrompt(t *testing.T) {
	svc, _, _ := newService(t)
	st, _ := svc.Start()
	for _, k := range []domain.Key{domain.KeyCF03, domain.KeyCF12} {
		res, err := svc.Header(context.Background(), st.State, k, hdr(nil))
		if err != nil || res.Next != domain.NextReturn || res.State.Screen != "" {
			t.Fatalf("key %d: %v %q", k, err, res.Next)
		}
	}
	res, err := svc.Header(context.Background(), st.State, domain.KeyCF04, hdr(map[string]string{"h1cust": "ac"}))
	if err != nil || res.Call == nil || res.Call.Program != domain.CallNW190 || res.Call.Key != "AC" || res.Next != "" {
		t.Fatalf("F4: %+v %v", res.Call, err)
	}
	if _, err := svc.Header(context.Background(), st.State, domain.KeyCF10, hdr(nil)); !isKind(err, domainerr.InvalidArgument) {
		t.Fatalf("F10 on the header: %v", err)
	}
}

func TestResume_CustomerPromptReturnsToHeaderWithTheKey(t *testing.T) {
	svc, _, _ := newService(t)
	st, _ := svc.Start()
	res, _ := svc.Header(context.Background(), st.State, domain.KeyCF04, hdr(nil))
	back, err := svc.Resume(context.Background(), res.State, domain.Call{Program: domain.CallNW190, Key: "ZED"})
	if err != nil || back.Next != domain.FormatHeader || back.Order.H1Cust != "ZED" {
		t.Fatalf("%+v %v", back.Order.H1Cust, err)
	}
	if _, err := svc.Resume(context.Background(), res.State, domain.Call{Program: domain.CallNW490, Product: "1"}); !isKind(err, domainerr.InvalidArgument) {
		t.Fatalf("wrong program: %v", err)
	}
	if _, err := svc.Resume(context.Background(), st.State, domain.Call{Program: domain.CallNW190}); !isKind(err, domainerr.InvalidArgument) {
		t.Fatalf("no pending call: %v", err)
	}
}

func TestLines_CalcDefaultsExtendsAndTotals(t *testing.T) {
	svc, repo, _ := newService(t)
	res := toLines(t, svc, nil)
	// Line 1: price and qty default (10.00 x 1), 15% discount. Line 2: 3.33 x 3 less 10%:
	// gross 9.99, discount 0.999 rounded 1.00, extended 8.99.
	res, err := svc.Lines(context.Background(), res.State, domain.KeyEnter, lin(map[string]string{
		"lprd01": "100", "ldsc01": "15",
		"lprd02": "200", "lqty02": "3", "ldsc02": "10",
	}))
	if err != nil {
		t.Fatal(err)
	}
	o := res.Order
	if res.Next != domain.FormatLines || o.EditError {
		t.Fatalf("next %q %+v", res.Next, o)
	}
	if o.Lines[0].Prc != "10.00" || o.Lines[0].Qty != "1" || o.Lines[0].Ext != "8.50" || o.Lines[0].Nam != "Widget" {
		t.Fatalf("line 1 %+v", o.Lines[0])
	}
	if o.Lines[1].Prc != "3.33" || o.Lines[1].Ext != "8.99" {
		t.Fatalf("line 2 %+v", o.Lines[1])
	}
	if o.Lines[1].Nam != "Gadget Deluxe Edition With" { // XNAM(I) is 25 characters: MOVEL cuts the name
		if len(o.Lines[1].Nam) != 25 {
			t.Fatalf("name %q", o.Lines[1].Nam)
		}
	}
	if o.L0Tot != "17.49" || o.LineInd != "0000000000" {
		t.Fatalf("total %q ind %q", o.L0Tot, o.LineInd)
	}
	if o.Lines[2].Ext != "0.00" || o.Lines[2].Nam != "" {
		t.Fatalf("empty line %+v", o.Lines[2])
	}
	// One read per distinct product and call: no lookup is repeated inside the loop.
	repo.chains = 0
	_, err = svc.Lines(context.Background(), res.State, domain.KeyEnter, lin(map[string]string{
		"lprd01": "100", "lprd02": "100", "lprd03": "100", "lprd04": "200",
	}))
	if err != nil || repo.chains != 2 {
		t.Fatalf("product reads %d (%v)", repo.chains, err)
	}
}

func TestLines_ProductNotFoundSetsIndicatorAndMessage(t *testing.T) {
	svc, _, _ := newService(t)
	res := toLines(t, svc, nil)
	res, err := svc.Lines(context.Background(), res.State, domain.KeyEnter, lin(map[string]string{"lprd01": "100", "lprd03": "999"}))
	if err != nil {
		t.Fatal(err)
	}
	o := res.Order
	if !o.EditError || o.LineInd != "0010000000" || o.L0Msg != "CHECK ITEMS" || o.Lines[2].Nam != "*NOT FOUND" || o.Lines[2].Ext != "0.00" {
		t.Fatalf("%+v", o)
	}
	if o.L0Tot != "10.00" {
		t.Fatalf("total %q: valid lines still add up", o.L0Tot)
	}
	// F10 does not enter an order with a line in error; the next calc clears the indicators.
	res, err = svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(map[string]string{"lprd01": "100", "lprd03": "999"}))
	if err != nil || res.Next != domain.FormatLines || len(res.Spooled) != 0 {
		t.Fatalf("%v %q", err, res.Next)
	}
	res, err = svc.Lines(context.Background(), res.State, domain.KeyEnter, lin(map[string]string{"lprd01": "100"}))
	if err != nil || res.Order.EditError || res.Order.LineInd != "0000000000" {
		t.Fatalf("%v %+v", err, res.Order)
	}
}

func TestLines_NotFoundMovelKeepsTheTailOfThePreviousName(t *testing.T) {
	svc, repo, _ := newService(t)
	repo.products["300"] = domain.Product{Name: "Long product name here", Price: dec(domain.PicPrice, "1.00"), Stock: dec(domain.PicStock, "1")}
	res := toLines(t, svc, nil)
	res, _ = svc.Lines(context.Background(), res.State, domain.KeyEnter, lin(map[string]string{"lprd01": "300"}))
	if res.Order.Lines[0].Nam != "Long product name here" {
		t.Fatalf("%q", res.Order.Lines[0].Nam)
	}
	delete(repo.products, "300")
	res, _ = svc.Lines(context.Background(), res.State, domain.KeyEnter, lin(map[string]string{"lprd01": "300"}))
	if res.Order.Lines[0].Nam != "*NOT FOUNDct name here" {
		t.Fatalf("%q", res.Order.Lines[0].Nam)
	}
}

func TestLines_F10WithoutItemsSaysNoItems(t *testing.T) {
	svc, repo, _ := newService(t)
	res := toLines(t, svc, nil)
	res, err := svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(nil))
	if err != nil || res.Next != domain.FormatLines || res.Order.L0Msg != "NO ITEMS" || repo.writes != 0 {
		t.Fatalf("%v %q %q", err, res.Next, res.Order.L0Msg)
	}
	// The message is cleared by the next read (MOVE *BLANKS L0MSG).
	res, _ = svc.Lines(context.Background(), res.State, domain.KeyEnter, lin(nil))
	if res.Order.L0Msg != "" {
		t.Fatalf("%q", res.Order.L0Msg)
	}
}

func TestLines_EnterOnlyRecalculates(t *testing.T) {
	svc, repo, _ := newService(t)
	res := toLines(t, svc, nil)
	res, err := svc.Lines(context.Background(), res.State, domain.KeyEnter, lin(map[string]string{"lprd01": "100"}))
	if err != nil || res.Next != domain.FormatLines || repo.writes != 0 {
		t.Fatalf("%v %q", err, res.Next)
	}
}

func TestLines_F10WritesTheOrder(t *testing.T) {
	svc, repo, pr := newService(t)
	res := toLines(t, svc, map[string]string{"h1rdat": "010127", "h1frt": "5.00"})
	res, err := svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(map[string]string{
		"lprd01": "100", "lqty01": "2", "ldsc01": "15",
		"lprd03": "200", "lqty03": "1", "l0prt": "y",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Next != domain.FormatHeader || res.Order.H1Msg != "ORDER 0000123 ENTERED" {
		t.Fatalf("next %q msg %q", res.Next, res.Order.H1Msg)
	}
	// NXTORD after the ADD was 124: the order number is the value IN read, 123.
	h := repo.headers[0]
	if h.Order.Plain() != "123" || h.Customer != "ACME" || h.Employee.Plain() != "7" || h.OrderDate.Plain() != "1261225" ||
		h.RequiredDate.Plain() != "1270101" || h.ShippedDate.Plain() != "0" || h.Freight.Plain() != "5.00" || h.Status != "O" ||
		h.EnteredBy != "OPERATOR12" || h.EnteredDate.Plain() != "122526" {
		t.Fatalf("header %+v", h)
	}
	// OHTOTL is the items only: 10.00 x 2 less 15% is 17.00, plus 3.33; freight is not in it.
	if h.Total.Plain() != "20.33" {
		t.Fatalf("OHTOTL %s", h.Total.Plain())
	}
	if len(repo.lines) != 2 || repo.lines[0].Line.Plain() != "1" || repo.lines[1].Line.Plain() != "2" ||
		repo.lines[1].Product.Plain() != "200" || repo.lines[0].Discount.Plain() != "0.15" || repo.lines[0].Extended.Plain() != "17.00" ||
		repo.lines[0].Price.Plain() != "10.00" || repo.lines[1].Discount.Plain() != "0.00" {
		t.Fatalf("lines %+v", repo.lines)
	}
	// RKM02: stock is relieved per line.
	if len(repo.stock) != 2 || repo.stock[0] != (stockUpdate{"100", "50", "48"}) || repo.stock[1] != (stockUpdate{"200", "5", "4"}) {
		t.Fatalf("stock %+v", repo.stock)
	}
	if len(pr.orders) != 1 || pr.orders[0] != "123" || len(res.Spooled) != 1 || res.Spooled[0].Name != "NWINVOICE" {
		t.Fatalf("print %v %+v", pr.orders, res.Spooled)
	}
	// NEWORD ran: the header is clear for the next order, and the message stays on it.
	if res.Order.H1Ord != "0" || res.Order.H1Cust != "" || res.Order.Lines[0].Prd != "0" || res.Order.L0Prt != "N" || res.Order.H1Odat != "122526" {
		t.Fatalf("new order %+v", res.Order)
	}
}

func TestLines_NoPrintWhenNotRequested(t *testing.T) {
	svc, _, pr := newService(t)
	res := toLines(t, svc, nil)
	res, err := svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(map[string]string{"lprd01": "100"}))
	if err != nil || len(pr.orders) != 0 || len(res.Spooled) != 0 || res.Order.H1Msg != "ORDER 0000123 ENTERED" {
		t.Fatalf("%v %v", err, pr.orders)
	}
}

func TestLines_FailedPrintStillSaysEntered(t *testing.T) {
	svc, _, pr := newService(t)
	pr.err = errPrinter
	res := toLines(t, svc, nil)
	res, err := svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(map[string]string{"lprd01": "100", "l0prt": "Y"}))
	if err != nil || len(res.Spooled) != 0 || res.Order.H1Msg != "ORDER 0000123 ENTERED" {
		t.Fatalf("%v %+v", err, res.Order.H1Msg)
	}
}

func TestLines_SameProductOnTwoLinesRelievesStockTwice(t *testing.T) {
	svc, repo, _ := newService(t)
	res := toLines(t, svc, nil)
	_, err := svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(map[string]string{
		"lprd01": "100", "lqty01": "3", "lprd02": "100", "lqty02": "4"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.stock) != 2 || repo.stock[0].next != "47" || repo.stock[1].old != "47" || repo.stock[1].next != "43" {
		t.Fatalf("stock %+v", repo.stock)
	}
}

func TestLines_StockGoesNegativeLikePackedField(t *testing.T) {
	svc, repo, _ := newService(t)
	res := toLines(t, svc, nil)
	_, err := svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(map[string]string{"lprd02": "200", "lqty02": "8"}))
	if err != nil || repo.stock[0].next != "-3" {
		t.Fatalf("%v %+v", err, repo.stock)
	}
}

func TestLines_WriteFailuresAreReported(t *testing.T) {
	svc, repo, _ := newService(t)
	res := toLines(t, svc, nil)
	repo.conflict = true
	_, err := svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(map[string]string{"lprd01": "100"}))
	if !isKind(err, domainerr.Aborted) {
		t.Fatalf("stock conflict: %v", err)
	}
	repo.conflict = false
	repo.nextErr = domain.OrderNumberExhausted()
	_, err = svc.Lines(context.Background(), res.State, domain.KeyCF10, lin(map[string]string{"lprd01": "100"}))
	if !isKind(err, domainerr.FailedPrecondition) {
		t.Fatalf("data area: %v", err)
	}
}

func TestLines_KeysEndOrReturnToHeader(t *testing.T) {
	svc, _, _ := newService(t)
	res := toLines(t, svc, nil)
	back, err := svc.Lines(context.Background(), res.State, domain.KeyCF12, lin(nil))
	if err != nil || back.Next != domain.FormatHeader || back.Order.H1Cust != "ACME" {
		t.Fatalf("F12: %v %q", err, back.Next)
	}
	end, err := svc.Lines(context.Background(), res.State, domain.KeyCF03, lin(nil))
	if err != nil || end.Next != domain.NextReturn {
		t.Fatalf("F3: %v %q", err, end.Next)
	}
}

func TestResume_ProductPromptFillsFirstEmptyLine(t *testing.T) {
	svc, _, _ := newService(t)
	res := toLines(t, svc, nil)
	prompt, err := svc.Lines(context.Background(), res.State, domain.KeyCF04, lin(map[string]string{"lprd01": "100"}))
	if err != nil || prompt.Call == nil || prompt.Call.Program != domain.CallNW490 || prompt.Call.Product != "0" {
		t.Fatalf("%+v %v", prompt.Call, err)
	}
	back, err := svc.Resume(context.Background(), prompt.State, domain.Call{Program: domain.CallNW490, Product: "200"})
	if err != nil || back.Next != domain.FormatLines {
		t.Fatal(err)
	}
	o := back.Order
	if o.Lines[0].Prd != "100" || o.Lines[1].Prd != "200" || o.Lines[1].Nam == "" || !o.LookupFound {
		t.Fatalf("%+v", o.Lines[:2])
	}
	// A cancelled prompt hands back the zero it was given: the lines are only recalculated.
	back, err = svc.Resume(context.Background(), prompt.State, domain.Call{Program: domain.CallNW490, Product: "0"})
	if err != nil || back.Order.Lines[1].Prd != "0" || back.Order.Lines[0].Nam != "Widget" {
		t.Fatalf("%v %+v", err, back.Order.Lines[:2])
	}
	if _, err := svc.Resume(context.Background(), prompt.State, domain.Call{Program: domain.CallNW490, Product: "123456"}); !isKind(err, domainerr.InvalidArgument) {
		t.Fatalf("out of range: %v", err)
	}
}

func TestResume_ProductPromptWithFullOrder(t *testing.T) {
	svc, _, _ := newService(t)
	res := toLines(t, svc, nil)
	full := map[string]string{}
	for _, n := range []string{"01", "02", "03", "04", "05", "06", "07", "08", "09", "10"} {
		full["lprd"+n] = "100"
	}
	prompt, err := svc.Lines(context.Background(), res.State, domain.KeyCF04, lin(full))
	if err != nil {
		t.Fatal(err)
	}
	back, err := svc.Resume(context.Background(), prompt.State, domain.Call{Program: domain.CallNW490, Product: "200"})
	if err != nil || back.Order.L0Msg != "ORDER FULL" || back.Order.LookupFound {
		t.Fatalf("%v %q", err, back.Order.L0Msg)
	}
}

func TestValidation_RefusesOutOfRangeFields(t *testing.T) {
	svc, _, _ := newService(t)
	st, _ := svc.Start()
	ctx := context.Background()
	for name, in := range map[string]map[string]string{
		"negative employee":    hdr(map[string]string{"h1emp": "-1"}),
		"employee 6 digits":    hdr(map[string]string{"h1emp": "100000"}),
		"date 7 digits":        hdr(map[string]string{"h1odat": "1000000"}),
		"freight 3 decimals":   hdr(map[string]string{"h1frt": "1.234"}),
		"freight too large":    hdr(map[string]string{"h1frt": "123456.00"}),
		"freight not a number": hdr(map[string]string{"h1frt": "abc"}),
		"customer too long":    hdr(map[string]string{"h1cust": "TOOLONG"}),
		"ship name too long":   hdr(map[string]string{"h1snam": string(make([]byte, 41))}),
	} {
		if _, err := svc.Header(ctx, st.State, domain.KeyEnter, in); !isKind(err, domainerr.InvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
	res := toLines(t, svc, nil)
	for name, in := range map[string]map[string]string{
		"product 6 digits": lin(map[string]string{"lprd01": "100000"}),
		"discount 100":     lin(map[string]string{"ldsc01": "100"}),
		"price 8 digits":   lin(map[string]string{"lprc01": "100000.00"}),
		"negative qty":     lin(map[string]string{"lqty05": "-2"}),
	} {
		if _, err := svc.Lines(ctx, res.State, domain.KeyEnter, in); !isKind(err, domainerr.InvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestState_ScreensDoNotMix(t *testing.T) {
	svc, _, _ := newService(t)
	st, _ := svc.Start()
	if _, err := svc.Lines(context.Background(), st.State, domain.KeyEnter, lin(nil)); !isKind(err, domainerr.InvalidArgument) {
		t.Fatalf("lines on header state: %v", err)
	}
	res := toLines(t, svc, nil)
	if _, err := svc.Header(context.Background(), res.State, domain.KeyEnter, hdr(nil)); !isKind(err, domainerr.InvalidArgument) {
		t.Fatalf("header on lines state: %v", err)
	}
}

func TestDisplayStation_ValuesRefuseAndUppercase(t *testing.T) {
	svc, _, _ := newService(t)
	res := toLines(t, svc, nil)
	_, err := svc.Lines(context.Background(), res.State, domain.KeyEnter, lin(map[string]string{"l0prt": "X"}))
	var ref *screenstate.Refusal
	if !errors.As(err, &ref) || ref.Field != "l0prt" {
		t.Fatalf("%v", err)
	}
	// The customer key is upper-cased by the display station (no CHECK(LC)).
	st, _ := svc.Start()
	res2, err := svc.Header(context.Background(), st.State, domain.KeyEnter, hdr(map[string]string{"h1cust": "acme"}))
	if err != nil || res2.Order.H1Cust != "ACME" || res2.Next != domain.FormatLines {
		t.Fatalf("%v %q", err, res2.Order.H1Cust)
	}
	// Ship-to text keeps its case (CHECK(LC)).
	res3 := toLines(t, svc, map[string]string{"h1snam": "Mixed Case Co"})
	if res3.Order.H1Snam != "Mixed Case Co" {
		t.Fatalf("%q", res3.Order.H1Snam)
	}
}

func isKind(err error, k domainerr.Kind) bool {
	if err == nil {
		return false
	}
	kind, _ := domainerr.KindOf(err)
	return kind == k
}
