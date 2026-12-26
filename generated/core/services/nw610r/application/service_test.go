package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw610r/domain"
	"milton_prism/core/services/nw610r/screens"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/screenstate"
)

var errBoom = errors.New("boom")

// stub is an in-memory OrderRepository with a failure switch per method.
type stub struct {
	orders  []domain.OrderHeader
	names   map[string]string
	prods   map[string]string
	lines   map[string][]domain.OrderLine
	fail    map[string]bool
	cancel  domain.CancelResult
	company string
	reads   map[string]int
	hidden  map[string]bool // GetOrder finds nothing for these orders
}

func (s *stub) hit(m string) error {
	if s.reads == nil {
		s.reads = map[string]int{}
	}
	s.reads[m]++
	if s.fail[m] {
		return errBoom
	}
	return nil
}

func (s *stub) ListOrders(ctx context.Context, c string, all bool, limit int) ([]domain.OrderHeader, error) {
	if err := s.hit("ListOrders"); err != nil {
		return nil, err
	}
	var out []domain.OrderHeader
	for _, o := range s.orders {
		if all || strings.TrimRight(o.Customer, " ") == strings.TrimRight(c, " ") {
			out = append(out, o)
		}
	}
	return out, nil
}

func (s *stub) GetOrder(ctx context.Context, o cobolnum.Dec) (domain.OrderHeader, bool, error) {
	if err := s.hit("GetOrder"); err != nil {
		return domain.OrderHeader{}, false, err
	}
	for _, h := range s.orders {
		if h.Order.Plain() == o.Plain() && !s.hidden[o.Plain()] {
			return h, true, nil
		}
	}
	return domain.OrderHeader{}, false, nil
}

func (s *stub) OrderLines(ctx context.Context, o cobolnum.Dec) ([]domain.OrderLine, error) {
	if err := s.hit("OrderLines"); err != nil {
		return nil, err
	}
	return s.lines[o.Plain()], nil
}

func (s *stub) CustomerName(ctx context.Context, c string) (string, bool, error) {
	if err := s.hit("CustomerName"); err != nil {
		return "", false, err
	}
	n, ok := s.names[strings.TrimRight(c, " ")]
	return n, ok, nil
}

func (s *stub) ProductName(ctx context.Context, p cobolnum.Dec) (string, bool, error) {
	if err := s.hit("ProductName"); err != nil {
		return "", false, err
	}
	n, ok := s.prods[p.Plain()]
	return n, ok, nil
}

func (s *stub) CancelOrder(ctx context.Context, o cobolnum.Dec) (domain.CancelResult, error) {
	if err := s.hit("CancelOrder"); err != nil {
		return 0, err
	}
	return s.cancel, nil
}

func (s *stub) CompanyName(ctx context.Context) (string, error) {
	if err := s.hit("CompanyName"); err != nil {
		return "", err
	}
	return s.company, nil
}

func (s *stub) Ping(ctx context.Context) error { return s.hit("Ping") }

type spoolStub struct {
	files []string
	err   error
}

func (w *spoolStub) Write(ctx context.Context, name, order string, content []byte) (string, error) {
	if w.err != nil {
		return "", w.err
	}
	w.files = append(w.files, name+"-"+order)
	return name, nil
}

func dec(t *testing.T, pic cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := pic.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func newStub(t *testing.T) *stub {
	t.Helper()
	mk := func(ord, cust, stat string) domain.OrderHeader {
		return domain.OrderHeader{Order: dec(t, domain.PicOrd, ord), Customer: cust, Ordered: dec(t, domain.PicDate7, "1250731"),
			Required: dec(t, domain.PicDate7, "0"), Shipped: dec(t, domain.PicDate7, "0"), Freight: dec(t, domain.PicFreight, "1.00"),
			Total: dec(t, domain.PicMoney, "10.00"), Status: stat}
	}
	return &stub{
		orders:  []domain.OrderHeader{mk("1", "A    ", "O"), mk("2", "B    ", "O"), mk("3", "A    ", "S")},
		names:   map[string]string{"A": "Alpha Company Name That Is Long", "B": "Beta"},
		prods:   map[string]string{"10": "Widget"},
		lines:   map[string][]domain.OrderLine{"1": {{Line: dec(t, domain.PicLine, "1"), Product: dec(t, domain.PicProduct, "10"), Quantity: dec(t, domain.PicQty, "2"), Price: dec(t, domain.PicPrice, "3.00"), Discount: dec(t, domain.PicDisc, "0.00")}}},
		fail:    map[string]bool{},
		company: "ACME",
		cancel:  domain.CancelDone,
	}
}

func newSvc(t *testing.T, r *stub, w *spoolStub) *Service {
	t.Helper()
	cfg, err := screenstate.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewService(Deps{Repo: r, Spool: w, State: cfg, Descriptor: screens.Descriptor})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCymmdy(t *testing.T) {
	cases := map[string]string{"1250731": "73125", "0991231": "123199", "0000101": "10100", "0": "0", "9999999": "999999", "1000101": "10100"}
	for in, want := range cases {
		got, err := cymmdy(dec(t, domain.PicDate7, in))
		if err != nil || got.Plain() != want {
			t.Errorf("CYMMDY(%s) = %s %v, want %s", in, got.Plain(), err, want)
		}
	}
}

func TestNewServiceRefusesABadDescriptor(t *testing.T) {
	cfg, _ := screenstate.New([]byte("0123456789abcdef0123456789abcdef"))
	if _, err := NewService(Deps{State: cfg, Descriptor: []byte("{")}); err == nil {
		t.Fatal("bad json")
	}
	if _, err := NewService(Deps{State: cfg, Descriptor: []byte(`{"formats":[]}`)}); err == nil {
		t.Fatal("missing formats")
	}
}

func TestEveryPortFailureIsReturnedNotSwallowed(t *testing.T) {
	steps := []struct {
		method string
		call   func(*Service, string) error
	}{
		{"ListOrders", func(s *Service, _ string) error { _, err := s.Fmt01(context.Background(), "", ""); return err }},
		{"CustomerName", func(s *Service, _ string) error { _, err := s.Fmt01(context.Background(), "", ""); return err }},
	}
	for _, st := range steps {
		r := newStub(t)
		r.fail[st.method] = true
		if err := st.call(newSvc(t, r, &spoolStub{}), ""); !errors.Is(err, errBoom) {
			t.Errorf("%s: %v", st.method, err)
		}
	}
	if err := newSvc(t, newStub(t), &spoolStub{}).Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := newStub(t)
	r.fail["Ping"] = true
	if err := newSvc(t, r, &spoolStub{}).Ping(context.Background()); !errors.Is(err, errBoom) {
		t.Fatal("ping must surface the store error")
	}
}

// begin starts the program and returns the service, the state and the first page token.
func begin(t *testing.T, r *stub, w *spoolStub, lda string) (*Service, Reply) {
	t.Helper()
	s := newSvc(t, r, w)
	rep, err := s.Fmt01(context.Background(), lda, "")
	if err != nil {
		t.Fatal(err)
	}
	return s, rep
}

func TestPrintOfAnOrderThatIsNotFoundPrintsNothingButSaysPrinted(t *testing.T) {
	r := newStub(t)
	w := &spoolStub{}
	s, rep := begin(t, r, w, "")
	pg, _ := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State})
	if len(pg.Sfl.Rows) != 3 || len(pg.Sfl.Rows) == 0 {
		t.Fatalf("rows %d", len(pg.Sfl.Rows))
	}
	r.hidden = map[string]bool{"1": true} // order 1 disappears after the page was shown
	out, err := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: pg.State, Options: []string{"6", "", ""}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Message != "PRINTED" || len(out.Spooled) != 0 || len(w.files) != 0 {
		t.Fatalf("message %q spooled %v files %v", out.Message, out.Spooled, w.files)
	}
}

func TestPrintFailuresAreSwallowedLikeMonmsgButContextEndsTheCall(t *testing.T) {
	for _, fail := range []string{"CompanyName", "GetOrder", "CustomerName", "OrderLines", "ProductName"} {
		r := newStub(t)
		w := &spoolStub{}
		s, rep := begin(t, r, w, "")
		r.fail[fail] = true
		out, err := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State, Options: []string{"6", "", ""}})
		if fail == "CustomerName" {
			// the page read after the print needs it too: the failure is the call's
			if err == nil {
				t.Errorf("%s: want the page read to fail", fail)
			}
			continue
		}
		if err != nil || out.Message != "PRINTED" || len(out.Spooled) != 0 {
			t.Errorf("%s: %v %q %v", fail, err, out.Message, out.Spooled)
		}
	}
	// the spooler failing
	r := newStub(t)
	w := &spoolStub{err: errBoom}
	s, rep := begin(t, r, w, "")
	out, err := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State, Options: []string{"6", "", ""}})
	if err != nil || out.Message != "PRINTED" || len(out.Spooled) != 0 {
		t.Fatalf("spooler: %v %q", err, out.Message)
	}
	// a cancelled context is not swallowed
	r = newStub(t)
	s, rep = begin(t, r, &spoolStub{err: context.Canceled}, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = s.Sflrec(ctx, SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State, Options: []string{"6", "", ""}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestCancelMessagesAndFailure(t *testing.T) {
	cases := map[domain.CancelResult]string{
		domain.CancelNotFound: "NOT FOUND", domain.CancelShipped: "Shipped orders cannot be cancelled", domain.CancelDone: "CANCELLED",
	}
	for res, want := range cases {
		r := newStub(t)
		r.cancel = res
		s, rep := begin(t, r, &spoolStub{}, "")
		out, err := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State, Options: []string{"4", "", ""}})
		if err != nil || out.Message != want {
			t.Errorf("%v: %q %v", res, out.Message, err)
		}
	}
	r := newStub(t)
	s, rep := begin(t, r, &spoolStub{}, "")
	r.fail["CancelOrder"] = true
	if _, err := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State, Options: []string{"4", "", ""}}); !errors.Is(err, errBoom) {
		t.Fatalf("cancel failure: %v", err)
	}
}

func TestDisplayOfAMissingOrderIsNotFoundAndTheLoopGoesOn(t *testing.T) {
	r := newStub(t)
	s, rep := begin(t, r, &spoolStub{}, "")
	r.hidden = map[string]bool{"1": true}
	out, err := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State, Options: []string{"5", "5", ""}})
	if err != nil {
		t.Fatal(err)
	}
	// order 1 is gone (NOT FOUND, no screen), order 2 is shown; its message line is not on LINCTL
	if out.Next != NextLinctl || out.Linctl == nil || out.Linctl.Order.Plain() != "2" {
		t.Fatalf("next %q %+v", out.Next, out.Linctl)
	}
}

func TestPendingRowsSurviveTheDisplayAndEndWithTheirOwnScreens(t *testing.T) {
	r := newStub(t)
	s, rep := begin(t, r, &spoolStub{}, "")
	out, err := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State, Options: []string{"5", "5", "5"}})
	if err != nil {
		t.Fatal(err)
	}
	seen := []string{out.Linctl.Order.Plain()}
	for out.Next == NextLinctl {
		out, err = s.Linctl(context.Background(), KeyEnter, "", out.State)
		if err != nil {
			t.Fatal(err)
		}
		if out.Next == NextLinctl {
			seen = append(seen, out.Linctl.Order.Plain())
		}
	}
	if strings.Join(seen, ",") != "1,2,3" || out.Next != NextSflctl {
		t.Fatalf("displays %v then %q", seen, out.Next)
	}
}

func TestSealedStateThatThisVersionDoesNotKnowIsRefused(t *testing.T) {
	r := newStub(t)
	s := newSvc(t, r, &spoolStub{})
	bad := newState()
	bad.Mode = "X"
	sealed, err := s.seal(bad)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []func() error{
		func() error { _, err := s.Sflctl(context.Background(), SflctlIn{State: sealed}); return err },
		func() error { _, err := s.Fmt01(context.Background(), "", sealed); return err },
		func() error { _, err := s.Linctl(context.Background(), KeyEnter, "", sealed); return err },
	} {
		if err := call(); !domainerr.Is(err, domainerr.InvalidArgument) {
			t.Fatalf("got %v", err)
		}
	}
	short := newState()
	short.Msglin = "short"
	sealed, _ = s.seal(short)
	if _, err := s.Sflctl(context.Background(), SflctlIn{State: sealed}); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("short field: %v", err)
	}
}

func TestPagesPastTheEndOfAnEmptyOrShortListAreClamped(t *testing.T) {
	r := newStub(t)
	s, rep := begin(t, r, &spoolStub{}, "ZZZZZ")
	if rep.Message != "NO ORDERS" || rep.Sflctl.Ind31 {
		t.Fatalf("%q %v", rep.Message, rep.Sflctl.Ind31)
	}
	tok, _ := s.seal(sflToken{K: kindSfl, Cust: "ZZZZZ", Off: 24, Seed: domain.Fit(domain.CnamLen, "")})
	pg, err := s.sflPage(context.Background(), mustSflTok(t, s, tok))
	if err != nil || len(pg.Rows) != 0 || !pg.End || pg.Message != "" {
		t.Fatalf("%+v %v", pg, err)
	}
	lt := linToken{K: kindLin, Ord: "1", Off: 50, L1: domain.Fit(domain.NameLen, "")}
	pl, err := s.linPage(context.Background(), lt)
	if err != nil || len(pl.Rows) != 1 || pl.Message != RollMessage {
		t.Fatalf("%+v %v", pl, err)
	}
	if _, err = s.linPage(context.Background(), linToken{K: kindLin, Ord: "x", L1: domain.Fit(domain.NameLen, "")}); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("bad order in token: %v", err)
	}
}

func mustSflTok(t *testing.T, s *Service, sealed string) sflToken {
	t.Helper()
	tok, err := s.openSflToken(sealed)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestCustomerLookupsAreMemoizedPerCall(t *testing.T) {
	r := newStub(t)
	for i := 0; i < 40; i++ {
		r.orders = append(r.orders, r.orders[i%3])
	}
	s, rep := begin(t, r, &spoolStub{}, "")
	r.reads = nil
	if _, err := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State}); err != nil {
		t.Fatal(err)
	}
	if n := r.reads["CustomerName"]; n > 2*2 { // two distinct customers, read for the page and for its context
		t.Fatalf("%d customer reads for 2 distinct customers", n)
	}
}

func TestUnknownCustomerKeepsTheTailOfTheNameBefore(t *testing.T) {
	r := newStub(t)
	r.orders[1].Customer = "ZZZ  "
	s, rep := begin(t, r, &spoolStub{}, "")
	pg, err := s.Sflrec(context.Background(), SflrecIn{PageToken: rep.Sflctl.PageToken, State: rep.State})
	if err != nil {
		t.Fatal(err)
	}
	// row 1 "Alpha Company Name " (20), row 2 unknown: "*UNKNOWN" + positions 9-20 of row 1
	if got := pg.Sfl.Rows[0].CustName; got != "Alpha Company Name T" {
		t.Fatalf("row 1: %q", got)
	}
	if got := pg.Sfl.Rows[1].CustName; got != "*UNKNOWNmpany Name T" {
		t.Fatalf("row 2: %q", got)
	}
}
