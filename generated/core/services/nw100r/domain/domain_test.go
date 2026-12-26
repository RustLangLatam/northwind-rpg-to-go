package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"milton_prism/core/services/nw100r/domain"
	"milton_prism/core/shared/domainerr"
)

func TestEdtChk_SetsAndClearsTheErrorIndicators(t *testing.T) {
	var ind domain.Indicators
	ind.EdtChk("", "", "12a", "(555) 1-2.3")
	if !ind.Error || !ind.NameReq || !ind.CntyReq || !ind.PhonBad || ind.FaxBad {
		t.Fatalf("%+v", ind)
	}
	ind.EdtChk("Acme", "USA", "(555) 123-45.6", "")
	if ind.Error || ind.NameReq || ind.CntyReq || ind.PhonBad || ind.FaxBad {
		t.Fatalf("EDTCHK clears 50 51 53 54 57 first: %+v", ind)
	}
	ind.EdtChk("Acme", "USA", "", "fax#")
	if !ind.Error || !ind.FaxBad || ind.PhonBad {
		t.Fatalf("%+v", ind)
	}
}

func TestEdtChk_LeavesTheIndicatorsItDoesNotOwn(t *testing.T) {
	ind := domain.Indicators{CustExists: true, CustReq: true, Protectkey: true}
	ind.EdtChk("Acme", "USA", "", "")
	if !ind.CustExists || !ind.CustReq || !ind.Protectkey {
		t.Fatalf("55, 56 and 40 are not EDTCHK's: %+v", ind)
	}
}

func TestErrMsg_FirstFieldInDdsOrder(t *testing.T) {
	cases := []struct {
		ind  domain.Indicators
		want string
	}{
		{domain.Indicators{}, ""},
		{domain.Indicators{CustExists: true, CustReq: true}, "Customer already exists"},
		{domain.Indicators{CustReq: true, NameReq: true}, "Customer no. required"},
		{domain.Indicators{NameReq: true, CntyReq: true}, "Company name required"},
		{domain.Indicators{CntyReq: true, PhonBad: true}, "Country is required"},
		{domain.Indicators{PhonBad: true, FaxBad: true}, "Phone has bad chars"},
		{domain.Indicators{FaxBad: true}, "Fax has bad chars"},
	}
	for _, c := range cases {
		if got := c.ind.ErrMsg(); got != c.want {
			t.Errorf("%+v: %q want %q", c.ind, got, c.want)
		}
	}
}

func TestUdate_MmddyyAcrossTheCentury(t *testing.T) {
	loc := time.FixedZone("test", 0)
	cases := []struct {
		at   time.Time
		want string
	}{
		{time.Date(1999, 12, 31, 23, 59, 59, 0, loc), "123199"},
		{time.Date(2000, 1, 1, 0, 0, 0, 0, loc), "010100"},
		{time.Date(2024, 3, 5, 12, 0, 0, 0, loc), "030524"},
		{time.Date(2100, 2, 1, 12, 0, 0, 0, loc), "020100"},
	}
	for _, c := range cases {
		d, err := domain.Udate(c.at)
		if err != nil {
			t.Fatal(err)
		}
		want, err := domain.ParseDate(c.want)
		if err != nil || d.Cmp(want) != 0 {
			t.Fatalf("%v: %s want %s", c.at, d.Plain(), c.want)
		}
	}
}

func TestMsg_TableAndMovelKeepsTheRightOfMsglin(t *testing.T) {
	m := domain.MoveMsg(domain.BlankMsglin(), 6)
	if m.Trimmed() != "No customers found" || m.Len() != domain.LenMsglin {
		t.Fatalf("%q", m.String())
	}
	m = domain.MoveMsg(domain.BlankMsglin(), 1)
	if m.String()[50:] != strings.Repeat(" ", 28) {
		t.Fatal("MOVEL of a 50-character element leaves characters 51 to 78 alone")
	}
	for n := 1; n <= 8; n++ {
		if domain.Msg(n).Len() != domain.LenMsg {
			t.Fatalf("MSG(%d)", n)
		}
	}
}

func TestPoskey_IsTheFirst20CharactersOfC1pos(t *testing.T) {
	if got := domain.Poskey("NORD  "); got != "NORD" {
		t.Fatalf("%q", got)
	}
	if got := domain.Poskey(strings.Repeat("A", 30)); got != strings.Repeat("A", 20) {
		t.Fatalf("%q", got)
	}
}

func TestLda_PaddingAndCustomerInTheFirstFive(t *testing.T) {
	lda, err := domain.PadLda("")
	if err != nil || len(lda) != 1024 || strings.TrimSpace(lda) != "" {
		t.Fatal(err)
	}
	out, err := domain.LdaWithCust("12345REST", "AB")
	if err != nil || out[:5] != "AB   " || out[5:9] != "REST" || len(out) != 1024 {
		t.Fatalf("%q %v", out[:12], err)
	}
	if _, err := domain.PadLda(strings.Repeat("x", 1025)); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("1025 characters: %v", err)
	}
	if _, err := domain.PadLda("é"); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("a character that is not single-byte: %v", err)
	}
	if _, err := domain.LdaWithCust("é", "A"); err == nil {
		t.Fatal("LDA with a non single-byte character")
	}
	if _, err := domain.LdaWithCust("", "é"); err == nil {
		t.Fatal("customer with a non single-byte character")
	}
}

func TestUser_IsAProfileName(t *testing.T) {
	if got := domain.User("alice.smith@example.com"); got != "ALICESMITH" {
		t.Fatalf("%q", got)
	}
	if got := domain.User("é!"); got != "" {
		t.Fatalf("%q", got)
	}
}

func TestErrors_CarryTheirKindAndCode(t *testing.T) {
	cases := []struct {
		err  error
		kind domainerr.Kind
		code string
	}{
		{domain.ErrInvalidScreenState(), domainerr.InvalidArgument, domain.CodeInvalidScreenState},
		{domain.ErrFieldTooLong("c1pos", 20), domainerr.InvalidArgument, domain.CodeFieldTooLong},
		{domain.ErrInvalidPageToken(), domainerr.InvalidArgument, domain.CodeInvalidPageToken},
		{domain.ErrInvalidLda(), domainerr.InvalidArgument, domain.CodeInvalidLda},
		{domain.ErrUnknownSubfileRow(), domainerr.InvalidArgument, domain.CodeUnknownSubfileRow},
		{domain.ErrWrongScreen("SFLCTL"), domainerr.FailedPrecondition, domain.CodeWrongScreen},
		{domain.ErrInvalidCallReturn(), domainerr.InvalidArgument, domain.CodeInvalidCallReturn},
		{domain.ErrUnknownKey(), domainerr.InvalidArgument, domain.CodeUnknownKey},
		{domain.ErrCustomerExists(), domainerr.AlreadyExists, domain.CodeAlreadyExists},
		{domain.ErrNotRepresentable(), domainerr.InvalidArgument, domain.CodeNotRepresentable},
	}
	for _, c := range cases {
		k, msg := domainerr.KindOf(c.err)
		if k != c.kind || !strings.HasPrefix(msg, c.code+" Failure_") {
			t.Errorf("%v: %v %q", c.err, k, msg)
		}
		if !domainerr.Is(c.err, c.kind) || errors.Unwrap(c.err) != nil {
			t.Errorf("%v", c.err)
		}
	}
}

func TestFieldTooLong_StatesTheRange(t *testing.T) {
	_, msg := domainerr.KindOf(domain.ErrFieldTooLong("d1name", 40))
	if !strings.Contains(msg, "0 to 40") {
		t.Fatal(msg)
	}
}

func TestCustomerSame_ComparesEveryColumnUnderBlankPadding(t *testing.T) {
	a := domain.Customer{Cust: "C1", Name: "Acme", CrDt: domain.ZeroDate(), ChDt: domain.ZeroDate()}
	b := a
	b.Name = "Acme   "
	if !a.Same(b) {
		t.Fatal("trailing blanks do not count")
	}
	b.Fax = "1"
	if a.Same(b) {
		t.Fatal("a column differs")
	}
	b = a
	b.ChDt, _ = domain.ParseDate("5")
	if a.Same(b) {
		t.Fatal("a date differs")
	}
}
