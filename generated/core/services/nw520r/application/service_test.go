package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"milton_prism/core/services/nw520r"
	"milton_prism/core/services/nw520r/application"
	"milton_prism/core/services/nw520r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/screenstate"
)

var errBoom = errors.New("boom")

func trim(s string) string { return strings.TrimRight(s, " ") }

type memCustomers struct {
	names map[string]string
	err   error
}

func (m *memCustomers) Name(_ context.Context, c string) (string, bool, error) {
	if m.err != nil {
		return "", false, m.err
	}
	n, ok := m.names[trim(c)]
	return n, ok, nil
}

type memCodes struct {
	desc  map[string]string // by code, table DEM
	err   error
	calls int
}

func (m *memCodes) Description(_ context.Context, tt, code string) (string, bool, error) {
	m.calls++
	if m.err != nil {
		return "", false, m.err
	}
	if tt != domain.TypeDemographic {
		return "", false, nil
	}
	d, ok := m.desc[trim(code)]
	return d, ok, nil
}

type memDemos struct {
	rows                                 map[string][]string
	listErr, existsErr, addErr, removeEr error
}

func (m *memDemos) List(_ context.Context, c string, limit int) ([]string, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	out := append([]string(nil), m.rows[trim(c)]...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memDemos) Exists(_ context.Context, c, t string) (bool, error) {
	if m.existsErr != nil {
		return false, m.existsErr
	}
	for _, r := range m.rows[trim(c)] {
		if trim(r) == trim(t) {
			return true, nil
		}
	}
	return false, nil
}

func (m *memDemos) Add(_ context.Context, c, t string) error {
	if m.addErr != nil {
		return m.addErr
	}
	m.rows[trim(c)] = append(m.rows[trim(c)], trim(t))
	return nil
}

func (m *memDemos) Remove(_ context.Context, c, t string) (bool, error) {
	if m.removeEr != nil {
		return false, m.removeEr
	}
	rows := m.rows[trim(c)]
	for i, r := range rows {
		if trim(r) == trim(t) {
			m.rows[trim(c)] = append(append([]string(nil), rows[:i]...), rows[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

type env struct {
	svc *application.Service
	cu  *memCustomers
	co  *memCodes
	de  *memDemos
}

func newEnv(t *testing.T) *env {
	t.Helper()
	formats, err := screenstate.FormatsFromDescriptor(nw520r.Descriptor())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{
		cu: &memCustomers{names: map[string]string{"C0001": "ACME CORP"}},
		co: &memCodes{desc: map[string]string{"GOLD": "Gold customer", "SILVER": "Silver customer", "PLAT": "Platinum"}},
		de: &memDemos{rows: map[string][]string{"C0001": {"GOLD", "OLDTYPE", "SILVER"}, "C0002": {"OTHER"}}},
	}
	e.svc = application.NewService(e.cu, e.co, e.de, formats)
	return e
}

func kindOf(t *testing.T, err error) domainerr.Kind {
	t.Helper()
	k, _ := domainerr.KindOf(err)
	return k
}

func TestStart_OK(t *testing.T) {
	e := newEnv(t)
	out, err := e.svc.Start(context.Background(), "C0001")
	if err != nil {
		t.Fatal(err)
	}
	if out.Screen != domain.ScreenSflctl || out.Message != "" || len(out.MsgLin) != 78 {
		t.Fatalf("screen %q message %q msglin len %d", out.Screen, out.Message, len(out.MsgLin))
	}
	v := out.Sfl
	if v.H1Key != "C0001" || trim(v.H1Name) != "ACME CORP" || len(v.H1Name) != 40 {
		t.Fatalf("header %q %q", v.H1Key, v.H1Name)
	}
	if !v.SubfileDisplay || !v.SubfileDisplayControl || v.SubfileClear || !v.SubfileEnd {
		t.Fatalf("indicators %+v", v)
	}
}

func TestStart_CustomerNotOnFile(t *testing.T) {
	e := newEnv(t)
	out, err := e.svc.Start(context.Background(), "C9999")
	if err != nil {
		t.Fatal(err)
	}
	if trim(out.Sfl.H1Name) != "Employee not on file" || len(out.Sfl.H1Name) != 40 {
		t.Fatalf("h1name %q", out.Sfl.H1Name)
	}
	// No CUSDEM record either: indicator 31 stays off and MSG(2) is the message line.
	if out.Sfl.SubfileDisplay || out.Message != "No territories assigned" {
		t.Fatalf("display %v message %q", out.Sfl.SubfileDisplay, out.Message)
	}
	if trim(out.MsgLin) != "No territories assigned" || len(out.MsgLin) != 78 {
		t.Fatalf("msglin %q", out.MsgLin)
	}
}

func TestStart_BlankCustomerIsNotOnFile(t *testing.T) {
	e := newEnv(t)
	out, err := e.svc.Start(context.Background(), "")
	if err != nil || out.Sfl.H1Key != "     " {
		t.Fatalf("%v %q", err, out.Sfl.H1Key)
	}
}

func TestStart_InvalidCustomer(t *testing.T) {
	e := newEnv(t)
	for _, c := range []string{"TOOLONG", "ÄÖ"} {
		_, err := e.svc.Start(context.Background(), c)
		if kindOf(t, err) != domainerr.InvalidArgument {
			t.Errorf("%q: %v", c, err)
		}
	}
}

func TestStart_PortErrors(t *testing.T) {
	e := newEnv(t)
	e.cu.err = errBoom
	if _, err := e.svc.Start(context.Background(), "C0001"); !errors.Is(err, errBoom) {
		t.Fatalf("customers: %v", err)
	}
	e = newEnv(t)
	e.de.listErr = errBoom
	if _, err := e.svc.Start(context.Background(), "C0001"); !errors.Is(err, errBoom) {
		t.Fatalf("list: %v", err)
	}
	e = newEnv(t)
	e.co.err = errBoom
	if _, err := e.svc.Start(context.Background(), "C0001"); !errors.Is(err, errBoom) {
		t.Fatalf("codes: %v", err)
	}
}

func TestStart_StoredTextOutsideSingleByte(t *testing.T) {
	e := newEnv(t)
	e.cu.names["C0001"] = "Müller GmbH"
	_, err := e.svc.Start(context.Background(), "C0001")
	if kindOf(t, err) != domainerr.FailedPrecondition {
		t.Fatalf("%v", err)
	}
}

func TestPage_RowsAndDescriptions(t *testing.T) {
	e := newEnv(t)
	out, err := e.svc.Start(context.Background(), "C0001")
	if err != nil {
		t.Fatal(err)
	}
	tok := out.Token()
	p, err := e.svc.Page(context.Background(), "C0001", tok.Seed, tok.Offset)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Rows) != 3 || !p.End || p.Message != "" {
		t.Fatalf("%+v", p)
	}
	for _, r := range p.Rows {
		if len(r.Opt) != 1 || len(r.Code) != 10 || len(r.Desc) != 50 {
			t.Fatalf("row lengths %+v", r)
		}
	}
	if trim(p.Rows[0].Code) != "GOLD" || trim(p.Rows[0].Desc) != "Gold customer" {
		t.Fatalf("%+v", p.Rows[0])
	}
	// MOVEL '*NOT ON FILE' S1DESC has no pad: the 13th character of the previous
	// description ("Gold customer", 13 characters) is still there.
	if trim(p.Rows[1].Desc) != "*NOT ON FILEr" {
		t.Fatalf("not-on-file row %q", p.Rows[1].Desc)
	}
	if trim(p.Rows[2].Desc) != "Silver customer" {
		t.Fatalf("%q", p.Rows[2].Desc)
	}
}

func TestPage_MemoizesTheCodeLookup(t *testing.T) {
	e := newEnv(t)
	e.de.rows["C0001"] = []string{"GOLD", "GOLD", "GOLD"}
	if _, err := e.svc.Start(context.Background(), "C0001"); err != nil {
		t.Fatal(err)
	}
	if e.co.calls != 1 {
		t.Fatalf("CODTBL read %d times for one distinct code", e.co.calls)
	}
}

func TestPage_PagingAndPastTheEnd(t *testing.T) {
	e := newEnv(t)
	var types []string
	for i := 1; i <= 25; i++ {
		types = append(types, "T"+string(rune('A'+i/10))+string(rune('0'+i%10)))
	}
	e.de.rows["C0003"] = types
	ctx := context.Background()
	seed := strings.Repeat(" ", 50)
	p, err := e.svc.Page(ctx, "C0003", seed, 0)
	if err != nil || len(p.Rows) != 12 || p.End || p.NextOffset != 12 {
		t.Fatalf("%v %+v", err, p)
	}
	p, err = e.svc.Page(ctx, "C0003", seed, 24)
	if err != nil || len(p.Rows) != 1 || !p.End {
		t.Fatalf("%v %+v", err, p)
	}
	// Past the last row: the last page and the system message.
	p, err = e.svc.Page(ctx, "C0003", seed, 36)
	if err != nil || len(p.Rows) != 1 || p.Message != domain.MsgRollPastEnd {
		t.Fatalf("%v %+v", err, p)
	}
	// An empty subfile has no page to roll to.
	p, err = e.svc.Page(ctx, "C7777", seed, 12)
	if err != nil || len(p.Rows) != 0 || !p.End || p.Message != "" {
		t.Fatalf("%v %+v", err, p)
	}
	if _, err := e.svc.Page(ctx, "TOOLONG", seed, 0); err == nil {
		t.Fatal("PCUST over 5 characters accepted")
	}
	e.de.listErr = errBoom
	if _, err := e.svc.Page(ctx, "C0003", seed, 0); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}

func TestSubfileIsCappedAtSFLSIZ(t *testing.T) {
	e := newEnv(t)
	var types []string
	for i := 0; i < 130; i++ {
		types = append(types, "X"+string(rune('A'+i/26))+string(rune('A'+i%26)))
	}
	e.de.rows["C0003"] = types
	seed := strings.Repeat(" ", 50)
	total := 0
	for off := 0; ; off += domain.PageSize {
		p, err := e.svc.Page(context.Background(), "C0003", seed, off)
		if err != nil {
			t.Fatal(err)
		}
		total += len(p.Rows)
		if p.End {
			break
		}
	}
	if total != domain.SubfileSize {
		t.Fatalf("%d rows loaded, want %d", total, domain.SubfileSize)
	}
}

func startState(t *testing.T, e *env) application.State {
	t.Helper()
	out, err := e.svc.Start(context.Background(), "C0001")
	if err != nil {
		t.Fatal(err)
	}
	return out.State
}

func TestPressSflctl_ExitKeys(t *testing.T) {
	for _, k := range []domain.Key{domain.KeyCF03, domain.KeyCF12} {
		e := newEnv(t)
		out, err := e.svc.PressSflctl(context.Background(), startState(t, e), "C0001", k, nil)
		if err != nil || out.Screen != domain.ScreenReturn || out.ReturnPCust != "C0001" {
			t.Fatalf("key %v: %v %+v", k, err, out)
		}
	}
}

func TestPressSflctl_EnterWithoutChangesReloads(t *testing.T) {
	e := newEnv(t)
	out, err := e.svc.PressSflctl(context.Background(), startState(t, e), "C0001", domain.KeyEnter, nil)
	if err != nil || out.Screen != domain.ScreenSflctl || out.Message != "" || len(e.de.rows["C0001"]) != 3 {
		t.Fatalf("%v %+v", err, out)
	}
}

func TestPressSflctl_Option4RemovesTheType(t *testing.T) {
	e := newEnv(t)
	st := startState(t, e)
	rows := []domain.SubfileRow{{Opt: "4", Code: "GOLD", Desc: ""}, {Opt: " ", Code: "SILVER"}}
	out, err := e.svc.PressSflctl(context.Background(), st, "C0001", domain.KeyEnter, rows)
	if err != nil {
		t.Fatal(err)
	}
	if out.Message != "Type removed" || len(e.de.rows["C0001"]) != 2 {
		t.Fatalf("message %q rows %v", out.Message, e.de.rows["C0001"])
	}
	for _, r := range e.de.rows["C0001"] {
		if r == "GOLD" {
			t.Fatal("GOLD still assigned")
		}
	}
	// Other customers' rows are untouched.
	if len(e.de.rows["C0002"]) != 1 {
		t.Fatal("another customer's type was removed")
	}
}

func TestPressSflctl_Option4OfAMissingRecordSaysNothing(t *testing.T) {
	e := newEnv(t)
	st := startState(t, e)
	out, err := e.svc.PressSflctl(context.Background(), st, "C0001", domain.KeyEnter, []domain.SubfileRow{{Opt: "4", Code: "GONE"}})
	if err != nil || out.Message != "" {
		t.Fatalf("%v %q", err, out.Message)
	}
}

func TestPressSflctl_LowerCaseOptionIsUpperCasedAndBlankIgnored(t *testing.T) {
	e := newEnv(t)
	st := startState(t, e)
	out, err := e.svc.PressSflctl(context.Background(), st, "C0001", domain.KeyEnter, []domain.SubfileRow{{Opt: " ", Code: "GOLD"}})
	if err != nil || out.Message != "" || len(e.de.rows["C0001"]) != 3 {
		t.Fatalf("%v %q", err, out.Message)
	}
}

func TestPressSflctl_OptionOutsideValuesIsRefused(t *testing.T) {
	e := newEnv(t)
	st := startState(t, e)
	_, err := e.svc.PressSflctl(context.Background(), st, "C0001", domain.KeyEnter, []domain.SubfileRow{{Opt: "X", Code: "GOLD"}})
	r, ok := application.IsRefusal(err)
	if !ok || r.Field != "s1opt" || r.Format != "SFLREC" || len(e.de.rows["C0001"]) != 3 {
		t.Fatalf("%v", err)
	}
}

func TestPressSflctl_CF06OpensTheAddFormatAndKeepsTheRowsForPRCOPT(t *testing.T) {
	e := newEnv(t)
	st := startState(t, e)
	ctx := context.Background()
	out, err := e.svc.PressSflctl(ctx, st, "C0001", domain.KeyCF06, []domain.SubfileRow{{Opt: "4", Code: "SILVER"}})
	if err != nil || out.Screen != domain.ScreenAddrec || out.Add.A1Code != strings.Repeat(" ", 10) {
		t.Fatalf("%v %+v", err, out)
	}
	if len(e.de.rows["C0001"]) != 3 {
		t.Fatal("PRCOPT ran before the add dialog ended")
	}
	// F12 leaves the dialog (it does not exit the program) and then PRCOPT reads the row.
	out, err = e.svc.PressAddrec(ctx, out.State, "C0001", domain.KeyCF12, "")
	if err != nil || out.Screen != domain.ScreenSflctl || out.Message != "Type removed" || len(e.de.rows["C0001"]) != 2 {
		t.Fatalf("%v %+v rows=%v", err, out, e.de.rows["C0001"])
	}
}

func TestPressSflctl_Errors(t *testing.T) {
	e := newEnv(t)
	st := startState(t, e)
	ctx := context.Background()
	if _, err := e.svc.PressSflctl(ctx, st, "C0009", domain.KeyEnter, nil); kindOf(t, err) != domainerr.InvalidArgument {
		t.Errorf("another customer: %v", err)
	}
	if _, err := e.svc.PressSflctl(ctx, st, "TOOLONG", domain.KeyEnter, nil); kindOf(t, err) != domainerr.InvalidArgument {
		t.Errorf("long pcust: %v", err)
	}
	for _, r := range []domain.SubfileRow{{Opt: "44"}, {Code: "ELEVENCHARS"}, {Desc: strings.Repeat("D", 51)}, {Opt: "€"}} {
		if _, err := e.svc.PressSflctl(ctx, st, "C0001", domain.KeyEnter, []domain.SubfileRow{r}); kindOf(t, err) != domainerr.InvalidArgument {
			t.Errorf("row %+v: %v", r, err)
		}
	}
	add, _ := e.svc.PressSflctl(ctx, st, "C0001", domain.KeyCF06, nil)
	if _, err := e.svc.PressSflctl(ctx, add.State, "C0001", domain.KeyEnter, nil); kindOf(t, err) != domainerr.FailedPrecondition {
		t.Errorf("wrong screen: %v", err)
	}
	e.de.removeEr = errBoom
	if _, err := e.svc.PressSflctl(ctx, st, "C0001", domain.KeyEnter, []domain.SubfileRow{{Opt: "4", Code: "GOLD"}}); !errors.Is(err, errBoom) {
		t.Errorf("remove: %v", err)
	}
	e.de.removeEr, e.de.listErr = nil, errBoom
	if _, err := e.svc.PressSflctl(ctx, st, "C0001", domain.KeyEnter, []domain.SubfileRow{{Opt: "4", Code: "GOLD"}}); !errors.Is(err, errBoom) {
		t.Errorf("list while reading the rows: %v", err)
	}
	e.de.listErr = nil
	if _, err := e.svc.PressSflctl(ctx, st, "C0001", domain.KeyEnter, nil); err != nil {
		t.Errorf("recovered: %v", err)
	}
}

func addState(t *testing.T, e *env) application.State {
	t.Helper()
	out, err := e.svc.PressSflctl(context.Background(), startState(t, e), "C0001", domain.KeyCF06, nil)
	if err != nil || out.Screen != domain.ScreenAddrec {
		t.Fatalf("%v %+v", err, out)
	}
	return out.State
}

func TestPressAddrec_AddsTheType(t *testing.T) {
	e := newEnv(t)
	st := addState(t, e)
	out, err := e.svc.PressAddrec(context.Background(), st, "C0001", domain.KeyEnter, "plat") // typed in lower case
	if err != nil {
		t.Fatal(err)
	}
	if out.Screen != domain.ScreenSflctl || out.Message != "Type added" {
		t.Fatalf("%+v", out)
	}
	found := false
	for _, r := range e.de.rows["C0001"] {
		found = found || r == "PLAT"
	}
	if !found {
		t.Fatalf("rows %v", e.de.rows["C0001"])
	}
}

func TestPressAddrec_CodeNotFoundRedisplaysWithIndicator51(t *testing.T) {
	e := newEnv(t)
	st := addState(t, e)
	out, err := e.svc.PressAddrec(context.Background(), st, "C0001", domain.KeyEnter, "nope")
	if err != nil {
		t.Fatal(err)
	}
	if out.Screen != domain.ScreenAddrec || !out.Add.CodeNotFound || out.Add.AlreadyAssigned || out.Message != "Code not found" {
		t.Fatalf("%+v", out)
	}
	if trim(out.Add.A1Code) != "NOPE" || len(out.Add.A1Code) != 10 || len(e.de.rows["C0001"]) != 3 {
		t.Fatalf("%q rows=%v", out.Add.A1Code, e.de.rows["C0001"])
	}
	// The next input clears the indicator; a valid code then goes through.
	out, err = e.svc.PressAddrec(context.Background(), out.State, "C0001", domain.KeyEnter, "PLAT")
	if err != nil || out.Message != "Type added" {
		t.Fatalf("%v %+v", err, out)
	}
}

func TestPressAddrec_AlreadyAssignedRedisplaysWithIndicator52(t *testing.T) {
	e := newEnv(t)
	st := addState(t, e)
	out, err := e.svc.PressAddrec(context.Background(), st, "C0001", domain.KeyEnter, "SILVER")
	if err != nil {
		t.Fatal(err)
	}
	if out.Screen != domain.ScreenAddrec || out.Add.CodeNotFound || !out.Add.AlreadyAssigned || out.Message != "Already assigned" {
		t.Fatalf("%+v", out)
	}
	if len(e.de.rows["C0001"]) != 3 {
		t.Fatal("a duplicate was written")
	}
}

func TestPressAddrec_BlankCodeIsLookedUpLikeAnyOther(t *testing.T) {
	e := newEnv(t)
	st := addState(t, e)
	out, err := e.svc.PressAddrec(context.Background(), st, "C0001", domain.KeyEnter, "")
	if err != nil || !out.Add.CodeNotFound {
		t.Fatalf("%v %+v", err, out)
	}
}

func TestPressAddrec_ExitKeysReturnToTheList(t *testing.T) {
	for _, k := range []domain.Key{domain.KeyCF03, domain.KeyCF12} {
		e := newEnv(t)
		out, err := e.svc.PressAddrec(context.Background(), addState(t, e), "C0001", k, "PLAT")
		if err != nil || out.Screen != domain.ScreenSflctl || out.Message != "" || len(e.de.rows["C0001"]) != 3 {
			t.Fatalf("key %v: %v %+v", k, err, out)
		}
	}
}

func TestPressAddrec_CF06IsEnter(t *testing.T) {
	e := newEnv(t)
	out, err := e.svc.PressAddrec(context.Background(), addState(t, e), "C0001", domain.KeyCF06, "PLAT")
	if err != nil || out.Message != "Type added" {
		t.Fatalf("%v %+v", err, out)
	}
}

func TestPressAddrec_Errors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st := addState(t, e)
	if _, err := e.svc.PressAddrec(ctx, st, "C0009", domain.KeyEnter, "PLAT"); kindOf(t, err) != domainerr.InvalidArgument {
		t.Errorf("another customer: %v", err)
	}
	if _, err := e.svc.PressAddrec(ctx, st, "C0001", domain.KeyEnter, "ELEVENCHARS"); kindOf(t, err) != domainerr.InvalidArgument {
		t.Errorf("long code: %v", err)
	}
	if _, err := e.svc.PressAddrec(ctx, st, "C0001", domain.KeyEnter, "€"); kindOf(t, err) != domainerr.InvalidArgument {
		t.Errorf("euro: %v", err)
	}
	if _, err := e.svc.PressAddrec(ctx, startState(t, e), "C0001", domain.KeyEnter, "PLAT"); kindOf(t, err) != domainerr.FailedPrecondition {
		t.Errorf("wrong screen: %v", err)
	}
	e.co.err = errBoom
	if _, err := e.svc.PressAddrec(ctx, st, "C0001", domain.KeyEnter, "PLAT"); !errors.Is(err, errBoom) {
		t.Errorf("codes: %v", err)
	}
	e.co.err, e.de.existsErr = nil, errBoom
	if _, err := e.svc.PressAddrec(ctx, st, "C0001", domain.KeyEnter, "PLAT"); !errors.Is(err, errBoom) {
		t.Errorf("exists: %v", err)
	}
	e.de.existsErr, e.de.addErr = nil, errBoom
	if _, err := e.svc.PressAddrec(ctx, st, "C0001", domain.KeyEnter, "PLAT"); !errors.Is(err, errBoom) {
		t.Errorf("add: %v", err)
	}
	e.de.addErr, e.de.listErr = nil, errBoom
	if _, err := e.svc.PressAddrec(ctx, st, "C0001", domain.KeyEnter, "PLAT"); !errors.Is(err, errBoom) {
		t.Errorf("reload after the add: %v", err)
	}
}
