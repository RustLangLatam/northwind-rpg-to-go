package application_test

import (
	"context"
	"sort"
	"strings"
	"testing"

	"milton_prism/core/services/nw500r/application"
	"milton_prism/core/services/nw500r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/screenstate"
)

// memRepo is an in-memory CODTBL: it stores every record, so tests seed other types too.
type memRepo struct {
	recs    map[[2]string]domain.Code
	failOn  string
	updates int
	racing  func() // runs before UpdateIfUnchanged: a second session's change
}

func newRepo(recs ...domain.Code) *memRepo {
	m := &memRepo{recs: map[[2]string]domain.Code{}}
	for _, r := range recs {
		m.recs[[2]string{strings.TrimRight(r.Type, " "), strings.TrimRight(r.Code, " ")}] = r
	}
	return m
}

func (m *memRepo) fail(op string) error {
	if m.failOn == op {
		return domainerr.New(domainerr.Unavailable, "down")
	}
	return nil
}

func (m *memRepo) ListByType(_ context.Context, typ string, limit int) ([]domain.Code, error) {
	if err := m.fail("list"); err != nil {
		return nil, err
	}
	var out []domain.Code
	for _, r := range m.recs {
		if strings.TrimRight(r.Type, " ") == strings.TrimRight(typ, " ") {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *memRepo) Get(_ context.Context, typ, code string) (domain.Code, bool, error) {
	if err := m.fail("get"); err != nil {
		return domain.Code{}, false, err
	}
	r, ok := m.recs[[2]string{strings.TrimRight(typ, " "), strings.TrimRight(code, " ")}]
	return r, ok, nil
}

func (m *memRepo) Insert(_ context.Context, rec domain.Code) error {
	if err := m.fail("insert"); err != nil {
		return err
	}
	k := [2]string{strings.TrimRight(rec.Type, " "), strings.TrimRight(rec.Code, " ")}
	if _, ok := m.recs[k]; ok {
		return domain.ErrExists
	}
	m.recs[k] = rec
	return nil
}

func (m *memRepo) UpdateIfUnchanged(_ context.Context, o domain.Code, desc, a1, a2 string) (int64, error) {
	if err := m.fail("update"); err != nil {
		return 0, err
	}
	if m.racing != nil {
		m.racing()
	}
	k := [2]string{strings.TrimRight(o.Type, " "), strings.TrimRight(o.Code, " ")}
	cur, ok := m.recs[k]
	t := func(s string) string { return strings.TrimRight(s, " ") }
	if !ok || t(cur.Desc) != t(o.Desc) || t(cur.Alt1) != t(o.Alt1) || t(cur.Alt2) != t(o.Alt2) {
		return 0, nil
	}
	cur.Desc, cur.Alt1, cur.Alt2 = desc, a1, a2
	m.recs[k] = cur
	m.updates++
	return 1, nil
}

func (m *memRepo) Delete(_ context.Context, typ, code string) (int64, error) {
	if err := m.fail("delete"); err != nil {
		return 0, err
	}
	k := [2]string{strings.TrimRight(typ, " "), strings.TrimRight(code, " ")}
	if _, ok := m.recs[k]; !ok {
		return 0, nil
	}
	delete(m.recs, k)
	return 1, nil
}

func (m *memRepo) Ping(context.Context) error { return m.fail("ping") }

func rec(typ, code, desc string) domain.Code { return domain.Code{Type: typ, Code: code, Desc: desc} }

func start(t *testing.T, r *memRepo, ptype string) (*application.Service, domain.Screen) {
	t.Helper()
	svc := application.NewService(r)
	scr, err := svc.Start(context.Background(), ptype)
	if err != nil {
		t.Fatal(err)
	}
	return svc, scr
}

func TestHeadingsFor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		ptype, title, alth, l1, l2 string
		i61, i62                   bool
	}{
		{"REG", "Regions", "", "", "", true, true},
		{"SHP", "Shippers", "Phone", "Phone . . .", "", false, true},
		{"CAT", "Product Categories", "Long desc", "Long desc .", "", false, true},
		{"TER", "Sales Territories", "Region", "", "Region code", true, false},
		{"DEM", "Customer Demographic Types", "", "", "", true, true},
		{"XYZ", "UNKNOWN", "", "", "", true, true},
		{"reg", "UNKNOWN", "", "", "", true, true}, // LOOKUP is case sensitive
	}
	for _, c := range cases {
		h := application.HeadingsFor(c.ptype)
		if strings.TrimRight(h.Title, " ") != c.title || strings.TrimRight(h.AltHead, " ") != c.alth ||
			strings.TrimRight(h.L1, " ") != c.l1 || strings.TrimRight(h.L2, " ") != c.l2 || h.Ind61 != c.i61 || h.Ind62 != c.i62 {
			t.Errorf("%s: %+v", c.ptype, h)
		}
		if len(h.Title) != domain.TitleLen || len(h.AltHead) != domain.AltHdLen || len(h.Type) != domain.TypeLen {
			t.Errorf("%s: fields are not fixed length: %+v", c.ptype, h)
		}
	}
}

func TestStart_LoadsOnlyTheTypeInKeyOrder(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "N", "North"), rec("SHP", "A", "Other type"), rec("REG", "E", "East"), rec("DEM", "B", "x"))
	_, scr := start(t, r, "REG")
	if scr.Next != domain.NextList || scr.Msglin != "" || len(scr.List.Rows) != 2 {
		t.Fatalf("%+v", scr)
	}
	if got := strings.TrimRight(scr.List.Rows[0].Code, " ") + strings.TrimRight(scr.List.Rows[1].Code, " "); got != "EN" {
		t.Fatalf("order %q", got)
	}
	if len(scr.List.Rows[0].Code) != 10 || len(scr.List.Rows[0].Desc) != 40 || len(scr.List.Rows[0].Alt) != 20 {
		t.Fatalf("row fields are not fixed length: %+v", scr.List.Rows[0])
	}
}

func TestStart_ShowsAlt1OrAlt2ByType(t *testing.T) {
	t.Parallel()
	c := domain.Code{Type: "TER", Code: "T1", Desc: "d", Alt1: "ALT-ONE", Alt2: "REG1"}
	_, scr := start(t, newRepo(c), "TER")
	if strings.TrimRight(scr.List.Rows[0].Alt, " ") != "REG1" {
		t.Fatalf("TER shows ALT2: %q", scr.List.Rows[0].Alt)
	}
	c.Type = "SHP"
	_, scr = start(t, newRepo(c), "SHP")
	if strings.TrimRight(scr.List.Rows[0].Alt, " ") != "ALT-ONE" {
		t.Fatalf("other types show ALT1: %q", scr.List.Rows[0].Alt)
	}
	long := domain.Code{Type: "CAT", Code: "C", Desc: strings.Repeat("D", 60), Alt1: strings.Repeat("A", 30)}
	_, scr = start(t, newRepo(long), "CAT")
	if scr.List.Rows[0].Desc != strings.Repeat("D", 40) || scr.List.Rows[0].Alt != strings.Repeat("A", 20) {
		t.Fatalf("MOVEL cuts on the right: %+v", scr.List.Rows[0])
	}
}

func TestStart_EmptyTableShowsMessage(t *testing.T) {
	t.Parallel()
	_, scr := start(t, newRepo(rec("SHP", "A", "x")), "REG")
	if scr.Msglin != domain.MsgNoCodes || len(scr.List.Rows) != 0 {
		t.Fatalf("%+v", scr)
	}
}

func TestStart_StopsAt200Rows(t *testing.T) {
	t.Parallel()
	r := newRepo()
	for i := 0; i < 201; i++ {
		r.recs[[2]string{"REG", string(rune('A'+i/26/26)) + string(rune('A'+i/26%26)) + string(rune('A'+i%26))}] = rec("REG", "x", "d")
	}
	_, scr := start(t, r, "REG")
	if len(scr.List.Rows) != 200 {
		t.Fatalf("%d rows", len(scr.List.Rows))
	}
}

func TestStart_Errors(t *testing.T) {
	t.Parallel()
	svc := application.NewService(newRepo())
	if _, err := svc.Start(context.Background(), "TOOL"); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("ptype over 3 characters: %v", err)
	}
	r := newRepo()
	r.failOn = "list"
	if _, err := application.NewService(r).Start(context.Background(), "REG"); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("store failure: %v", err)
	}
}

func TestStatus(t *testing.T) {
	t.Parallel()
	svc := application.NewService(newRepo())
	if s, err := svc.Status(context.Background(), "REG"); err != nil || s != "OK" {
		t.Fatal(s, err)
	}
	if _, err := svc.Status(context.Background(), "ABCD"); err == nil {
		t.Fatal("ptype too long")
	}
	r := newRepo()
	r.failOn = "list"
	if _, err := application.NewService(r).Status(context.Background(), "REG"); err == nil {
		t.Fatal("store failure")
	}
}

func TestListKey_ExitKeysReturn(t *testing.T) {
	t.Parallel()
	svc, scr := start(t, newRepo(), "REG")
	for _, k := range []domain.Key{domain.KeyCF03, domain.KeyCF12} {
		out, err := svc.ListKey(context.Background(), scr.State, k, nil)
		if err != nil || out.Next != domain.NextReturn {
			t.Fatal(k, out.Next, err)
		}
	}
}

func TestListKey_Errors(t *testing.T) {
	t.Parallel()
	svc, scr := start(t, newRepo(), "REG")
	if _, err := svc.ListKey(context.Background(), scr.State, domain.Key("CF99"), nil); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("unknown key: %v", err)
	}
	st := scr.State
	st.Mode = domain.ModeChange
	if _, err := svc.ListKey(context.Background(), st, domain.KeyEnter, nil); !domainerr.Is(err, domainerr.FailedPrecondition) {
		t.Fatalf("wrong screen: %v", err)
	}
}

func TestEnterWithoutRowsReloads(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "A", "a"))
	svc, scr := start(t, r, "REG")
	r.recs[[2]string{"REG", "B"}] = rec("REG", "B", "b")
	out, err := svc.ListKey(context.Background(), scr.State, domain.KeyEnter, nil)
	if err != nil || out.Next != domain.NextList || len(out.List.Rows) != 2 || out.Msglin != "" {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestChange_FullFlow(t *testing.T) {
	t.Parallel()
	r := newRepo(domain.Code{Type: "SHP", Code: "UPS", Desc: "United", Alt1: "555-0100"})
	svc, scr := start(t, r, "SHP")
	ctx := context.Background()
	out, err := svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "UPS"}})
	if err != nil || out.Next != domain.NextDetail {
		t.Fatalf("%+v %v", out, err)
	}
	d := out.Detail
	if d.Mode != "CHANGE    " || strings.TrimRight(d.D1.Code, " ") != "UPS" || strings.TrimRight(d.D1.Alt1, " ") != "555-0100" || d.Headings.Ind61 || !d.Headings.Ind62 {
		t.Fatalf("%+v", d)
	}
	// Code is protected (40) and ALT2 is not used by SHP (62, ND PR): typed values are ignored.
	out, err = svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Code: "HACK", Desc: "United Parcel", Alt1: "555-0199", Alt2: "ZZZ"})
	if err != nil || out.Next != domain.NextList || out.Msglin != domain.MsgChanged {
		t.Fatalf("%+v %v", out, err)
	}
	got := r.recs[[2]string{"SHP", "UPS"}]
	if strings.TrimRight(got.Desc, " ") != "United Parcel" || strings.TrimRight(got.Alt1, " ") != "555-0199" || strings.TrimRight(got.Alt2, " ") != "" {
		t.Fatalf("%+v", got)
	}
	if _, ok := r.recs[[2]string{"SHP", "HACK"}]; ok {
		t.Fatal("a protected field was changed")
	}
}

func TestChange_DescriptionRequiredThenFixed(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "N", "North"))
	svc, scr := start(t, r, "REG")
	ctx := context.Background()
	out, _ := svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "N"}})
	out, err := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "   "})
	if err != nil || out.Next != domain.NextDetail || !out.Detail.Ind51 || out.Detail.ErrMsg() != domain.ErrMsgDesc {
		t.Fatalf("%+v %v", out, err)
	}
	if r.updates != 0 {
		t.Fatal("nothing is written on an error")
	}
	out, err = svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "Northern"})
	if err != nil || out.Next != domain.NextList || r.updates != 1 {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestChange_TerritoryRegionCheck(t *testing.T) {
	t.Parallel()
	r := newRepo(domain.Code{Type: "TER", Code: "T1", Desc: "Terr", Alt2: "R1"}, rec("REG", "R1", "Region 1"), rec("REG", "R2", "Region 2"))
	svc, scr := start(t, r, "TER")
	ctx := context.Background()
	out, _ := svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "T1"}})
	if !out.Detail.Headings.Ind61 || out.Detail.Headings.Ind62 {
		t.Fatal("TER uses ALT2 and not ALT1")
	}
	bad, err := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "Terr", Alt2: "NOPE"})
	if err != nil || !bad.Detail.Ind58 || bad.Detail.ErrMsg() != domain.ErrMsgRegion || bad.Detail.Ind51 {
		t.Fatalf("%+v %v", bad, err)
	}
	blank, err := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "Terr", Alt2: ""})
	if err != nil || !blank.Detail.Ind58 {
		t.Fatal("a blank region code is not found either")
	}
	both, _ := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "", Alt2: "NOPE"})
	if !both.Detail.Ind51 || !both.Detail.Ind58 {
		t.Fatal("both errors are set")
	}
	ok, err := svc.DetailKey(ctx, bad.State, domain.KeyEnter, domain.Detail{Desc: "Terr", Alt2: "R2"})
	if err != nil || ok.Next != domain.NextList || strings.TrimRight(r.recs[[2]string{"TER", "T1"}].Alt2, " ") != "R2" {
		t.Fatalf("%+v %v", ok, err)
	}
	// The region must be in the REG table: the same code in another table does not count.
	r.recs[[2]string{"SHP", "R3"}] = rec("SHP", "R3", "x")
	other, _ := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "Terr", Alt2: "R3"})
	if !other.Detail.Ind58 {
		t.Fatal("region lookup is by type REG")
	}
}

func TestChange_NotFoundAndCancel(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "A", "a"))
	svc, scr := start(t, r, "REG")
	ctx := context.Background()
	out, err := svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "GONE"}})
	if err != nil || out.Next != domain.NextList || out.Msglin != domain.MsgNotFound {
		t.Fatalf("%+v %v", out, err)
	}
	for _, k := range []domain.Key{domain.KeyCF12, domain.KeyCF03} { // F3 only leaves the detail screen
		out, _ = svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "A"}})
		out, err = svc.DetailKey(ctx, out.State, k, domain.Detail{Desc: "changed"})
		if err != nil || out.Next != domain.NextList || out.Msglin != "" || r.updates != 0 {
			t.Fatalf("%s: %+v %v", k, out, err)
		}
	}
}

func TestChange_PendingRowsContinueAfterTheDetailScreen(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "A", "a"), rec("REG", "B", "b"), rec("REG", "C", "c"))
	svc, scr := start(t, r, "REG")
	ctx := context.Background()
	rows := []domain.Option{{Opt: "2", Code: "A"}, {Opt: "4", Code: "B"}, {Opt: "2", Code: "C"}, {Opt: "X", Code: "A"}}
	out, _ := svc.ListKey(ctx, scr.State, domain.KeyEnter, rows)
	if out.Next != domain.NextDetail || strings.TrimRight(out.Detail.D1.Code, " ") != "A" {
		t.Fatalf("%+v", out)
	}
	out, _ = svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "a2"})
	// B was deleted without a screen, then C's detail screen shows.
	if _, ok := r.recs[[2]string{"REG", "B"}]; ok {
		t.Fatal("row 4 deletes")
	}
	if out.Next != domain.NextDetail || strings.TrimRight(out.Detail.D1.Code, " ") != "C" {
		t.Fatalf("%+v", out)
	}
	out, _ = svc.DetailKey(ctx, out.State, domain.KeyCF12, domain.Detail{})
	// The last message set wins: "Code deleted" from row B; the list shows 2 rows.
	if out.Next != domain.NextList || out.Msglin != domain.MsgDeleted || len(out.List.Rows) != 2 {
		t.Fatalf("%+v", out)
	}
}

func TestChange_ConflictWithAnotherSession(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "A", "original"))
	svc, scr := start(t, r, "REG")
	ctx := context.Background()
	out, _ := svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "A"}})
	// A second session changes the record between the first session's screen and its Enter.
	other := r.recs[[2]string{"REG", "A"}]
	other.Desc = "by another job"
	r.recs[[2]string{"REG", "A"}] = other
	out, err := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "mine"})
	if err != nil || out.Next != domain.NextDetail || out.Message != screenstate.ConflictMessage {
		t.Fatalf("%+v %v", out, err)
	}
	if strings.TrimRight(out.Detail.D1.Desc, " ") != "by another job" || r.updates != 0 {
		t.Fatalf("the current record is shown and nothing is written: %+v", out.Detail)
	}
	// Pressing Enter again writes against the record just shown.
	out, err = svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "mine"})
	if err != nil || out.Next != domain.NextList || r.updates != 1 {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestChange_RecordDeletedByAnotherSession(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "A", "a"), rec("REG", "B", "b"))
	svc, scr := start(t, r, "REG")
	ctx := context.Background()
	out, _ := svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "A"}})
	delete(r.recs, [2]string{"REG", "A"})
	out, err := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Desc: "x"})
	if err != nil || out.Next != domain.NextList || out.Msglin != domain.MsgNotFound {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestDelete_NoConfirmation(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "A", "a"), rec("REG", "B", "b"), rec("SHP", "A", "same code, other table"))
	svc, scr := start(t, r, "REG")
	out, err := svc.ListKey(context.Background(), scr.State, domain.KeyEnter, []domain.Option{{Opt: "4", Code: "A"}})
	if err != nil || out.Msglin != domain.MsgDeleted || len(out.List.Rows) != 1 {
		t.Fatalf("%+v %v", out, err)
	}
	if _, ok := r.recs[[2]string{"SHP", "A"}]; !ok {
		t.Fatal("only the table's record is deleted")
	}
	// A record that is not there: no message at all.
	out, err = svc.ListKey(context.Background(), scr.State, domain.KeyEnter, []domain.Option{{Opt: "4", Code: "NOPE"}})
	if err != nil || out.Msglin != "" {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestAdd_FullFlowAndErrors(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "OLD", "old"))
	svc, scr := start(t, r, "REG")
	ctx := context.Background()
	out, err := svc.ListKey(ctx, scr.State, domain.KeyCF06, nil)
	if err != nil || out.Next != domain.NextDetail || out.Detail.Mode != "ADD       " || strings.TrimSpace(out.Detail.D1.Code) != "" {
		t.Fatalf("%+v %v", out, err)
	}
	blank, _ := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Code: "  ", Desc: "d"})
	if !blank.Detail.Ind56 || blank.Detail.ErrMsg() != domain.ErrMsgRequired {
		t.Fatalf("code required: %+v", blank.Detail)
	}
	dup, _ := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Code: "OLD", Desc: "d"})
	if !dup.Detail.Ind55 || dup.Detail.ErrMsg() != domain.ErrMsgExists {
		t.Fatalf("code exists: %+v", dup.Detail)
	}
	nodesc, _ := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Code: "NEW", Desc: ""})
	if !nodesc.Detail.Ind51 || len(r.recs) != 1 {
		t.Fatalf("description required: %+v", nodesc.Detail)
	}
	done, err := svc.DetailKey(ctx, out.State, domain.KeyEnter, domain.Detail{Code: "NEW", Desc: "New one", Alt1: "ignored", Alt2: "ignored"})
	if err != nil || done.Next != domain.NextList || done.Msglin != domain.MsgAdded || len(done.List.Rows) != 2 {
		t.Fatalf("%+v %v", done, err)
	}
	got := r.recs[[2]string{"REG", "NEW"}]
	if got.Type != "REG" || strings.TrimRight(got.Desc, " ") != "New one" || strings.TrimSpace(got.Alt1) != "" || strings.TrimSpace(got.Alt2) != "" {
		t.Fatalf("ND PR fields are not input: %+v", got)
	}
}

func TestAdd_ShipperKeepsPhone(t *testing.T) {
	t.Parallel()
	r := newRepo()
	svc, scr := start(t, r, "SHP")
	out, _ := svc.ListKey(context.Background(), scr.State, domain.KeyCF06, nil)
	if _, err := svc.DetailKey(context.Background(), out.State, domain.KeyEnter, domain.Detail{Code: "FED", Desc: "FedEx", Alt1: "555-1", Alt2: "x"}); err != nil {
		t.Fatal(err)
	}
	got := r.recs[[2]string{"SHP", "FED"}]
	if strings.TrimRight(got.Alt1, " ") != "555-1" || strings.TrimSpace(got.Alt2) != "" {
		t.Fatalf("%+v", got)
	}
}

func TestAdd_DuplicateWrittenBetweenCheckAndWrite(t *testing.T) {
	t.Parallel()
	r := newRepo()
	svc, scr := start(t, r, "REG")
	out, _ := svc.ListKey(context.Background(), scr.State, domain.KeyCF06, nil)
	rr := &raceInsert{memRepo: r}
	svc = application.NewService(rr)
	got, err := svc.DetailKey(context.Background(), out.State, domain.KeyEnter, domain.Detail{Code: "X", Desc: "d"})
	if err != nil || !got.Detail.Ind55 {
		t.Fatalf("%+v %v", got, err)
	}
}

type raceInsert struct{ *memRepo }

func (r *raceInsert) Insert(context.Context, domain.Code) error { return domain.ErrExists }

func TestAdd_CancelThenPendingRowsRun(t *testing.T) {
	t.Parallel()
	// F6 with 4 typed on a row and no Enter: after F12 on the add screen the row is deleted.
	r := newRepo(rec("REG", "A", "a"))
	svc, scr := start(t, r, "REG")
	out, _ := svc.ListKey(context.Background(), scr.State, domain.KeyCF06, []domain.Option{{Opt: "4", Code: "A"}})
	out, err := svc.DetailKey(context.Background(), out.State, domain.KeyCF12, domain.Detail{})
	if err != nil || out.Next != domain.NextList || len(r.recs) != 0 {
		t.Fatalf("%+v %v", out, err)
	}
	if out.Msglin != domain.MsgNoCodes {
		t.Fatalf("the load found no rows after the delete: %q", out.Msglin)
	}
}

func TestDetailKey_Errors(t *testing.T) {
	t.Parallel()
	r := newRepo(rec("REG", "A", "a"))
	svc, scr := start(t, r, "REG")
	ctx := context.Background()
	if _, err := svc.DetailKey(ctx, scr.State, domain.KeyEnter, domain.Detail{}); !domainerr.Is(err, domainerr.FailedPrecondition) {
		t.Fatalf("list state: %v", err)
	}
	chg, _ := svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "A"}})
	if _, err := svc.DetailKey(ctx, chg.State, domain.KeyCF06, domain.Detail{}); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("CF06 is not a key of the detail record: %v", err)
	}
	broken := chg.State
	broken.Orig = nil
	if _, err := svc.DetailKey(ctx, broken, domain.KeyEnter, domain.Detail{Desc: "x"}); !domainerr.Is(err, domainerr.InvalidArgument) {
		t.Fatalf("state without a record: %v", err)
	}
}

func TestStoreFailuresOnEveryPort(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, op := range []string{"get", "update", "delete", "insert", "list"} {
		r := newRepo(rec("REG", "A", "a"), rec("REG", "B", "b"))
		svc, scr := start(t, r, "REG")
		var err error
		switch op {
		case "get":
			r.failOn = op
			_, err = svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "A"}})
		case "delete":
			r.failOn = op
			_, err = svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "4", Code: "A"}})
		case "update":
			chg, _ := svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "A"}})
			r.failOn = op
			_, err = svc.DetailKey(ctx, chg.State, domain.KeyEnter, domain.Detail{Desc: "x"})
		case "insert":
			add, _ := svc.ListKey(ctx, scr.State, domain.KeyCF06, nil)
			r.failOn = op
			_, err = svc.DetailKey(ctx, add.State, domain.KeyEnter, domain.Detail{Code: "Z", Desc: "x"})
		case "list":
			r.failOn = op
			_, err = svc.ListKey(ctx, scr.State, domain.KeyEnter, nil)
		}
		if !domainerr.Is(err, domainerr.Unavailable) {
			t.Errorf("%s: %v", op, err)
		}
	}
	// The region check and the re-read after a conflict are store reads too.
	r := newRepo(domain.Code{Type: "TER", Code: "T", Desc: "d", Alt2: "R"})
	svc, scr := start(t, r, "TER")
	chg, _ := svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "T"}})
	r.failOn = "get"
	if _, err := svc.DetailKey(ctx, chg.State, domain.KeyEnter, domain.Detail{Desc: "d", Alt2: "R"}); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("region check: %v", err)
	}
	r2 := newRepo(rec("REG", "A", "a"))
	svc, scr = start(t, r2, "REG")
	chg, _ = svc.ListKey(ctx, scr.State, domain.KeyEnter, []domain.Option{{Opt: "2", Code: "A"}})
	r2.racing = func() {
		cur := r2.recs[[2]string{"REG", "A"}]
		cur.Desc = "other"
		r2.recs[[2]string{"REG", "A"}] = cur
		r2.failOn = "get"
	}
	if _, err := svc.DetailKey(ctx, chg.State, domain.KeyEnter, domain.Detail{Desc: "x"}); !domainerr.Is(err, domainerr.Unavailable) {
		t.Fatalf("re-read: %v", err)
	}
}

func TestFitMovesLikeMovel(t *testing.T) {
	t.Parallel()
	if got := domain.Fit(5, "ab"); got != "ab   " {
		t.Fatalf("%q", got)
	}
	if got := domain.Fit(3, "abcdef"); got != "abc" {
		t.Fatalf("%q", got)
	}
	if got := domain.Fit(4, "Äb"); got != "Äb  " { // a national character is one position
		t.Fatalf("%q", got)
	}
	if got := domain.Fit(2, "ÄÖÜ"); got != "ÄÖ" {
		t.Fatalf("%q", got)
	}
	if !domain.Fits(3, "Äbc") || domain.Fits(2, "Äbc") {
		t.Fatal("Fits counts characters")
	}
}
