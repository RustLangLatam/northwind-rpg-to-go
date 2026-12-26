package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"milton_prism/core/services/nw100r/application"
	"milton_prism/core/services/nw100r/domain"
	"milton_prism/core/services/nw100r/screens"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/screenstate"
)

var errBoom = errors.New("boom")

// memRepo is the port over a slice: no ordering, no key range; it is for the failure paths
// of the program, which the Db2 tests of the repository do not reach.
type memRepo struct {
	rows       []domain.Customer
	listErr    error
	getErr     error
	insertErr  error
	updateErr  error
	updateMiss bool // UpdateIfUnchanged matches no row
	getFailsAt int  // fail the Nth Get (1-based); 0 = use getErr for all
	gets       int
	inserted   []domain.Customer
}

func (m *memRepo) ListFrom(_ context.Context, _ string, limit int) ([]domain.Customer, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	var out []domain.Customer
	for _, c := range m.rows {
		if c.Stat != "D" && len(out) < limit {
			out = append(out, c)
		}
	}
	return out, nil
}

func (m *memRepo) Get(_ context.Context, cust string) (domain.Customer, bool, error) {
	m.gets++
	if m.getErr != nil && (m.getFailsAt == 0 || m.getFailsAt == m.gets) {
		return domain.Customer{}, false, m.getErr
	}
	for _, c := range m.rows {
		if c.Cust == cust {
			return c, true, nil
		}
	}
	return domain.Customer{}, false, nil
}

func (m *memRepo) Insert(_ context.Context, c domain.Customer) error {
	if m.insertErr != nil {
		return m.insertErr
	}
	m.inserted = append(m.inserted, c)
	return nil
}

func (m *memRepo) UpdateIfUnchanged(context.Context, domain.Customer, domain.Customer) (bool, error) {
	if m.updateErr != nil {
		return false, m.updateErr
	}
	return !m.updateMiss, nil
}

func (m *memRepo) Ping(context.Context) error { return m.listErr }

type user struct{}

func (user) JobUser(context.Context) string { return "TESTUSER" }

func newService(t *testing.T, repo *memRepo) *application.Service {
	t.Helper()
	key := make([]byte, screenstate.MinKeyLen)
	for i := range key {
		key[i] = byte(i + 7)
	}
	ss, err := screenstate.New(key)
	if err != nil {
		t.Fatal(err)
	}
	clock := svcruntime.NewClock(time.FixedZone("test", 0), func() time.Time { return time.Date(1999, 12, 31, 23, 0, 0, 0, time.FixedZone("test", 0)) })
	svc, err := application.New(repo, user{}, clock, ss, screens.Descriptor)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func rec(id, name string) domain.Customer {
	return domain.Customer{Cust: id, Name: name, Cnty: "X", CrDt: domain.ZeroDate(), ChDt: domain.ZeroDate()}
}

func TestNew_RejectsADescriptorWithoutTheFormats(t *testing.T) {
	ss, err := screenstate.New(make([]byte, screenstate.MinKeyLen))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := application.New(&memRepo{}, user{}, svcruntime.Clock{}, ss, []byte(`{}`)); err == nil {
		t.Fatal("a descriptor with no formats")
	}
	if _, err := application.New(&memRepo{}, user{}, svcruntime.Clock{}, ss, []byte(`{"formats":[{"name":"SFLCTL"}]}`)); err == nil {
		t.Fatal("a descriptor without DTLREC")
	}
	if _, err := application.New(&memRepo{}, user{}, svcruntime.Clock{}, ss, []byte(`not json`)); err == nil {
		t.Fatal("not json")
	}
}

func TestStart_ListFailureIsReturned(t *testing.T) {
	repo := &memRepo{listErr: errBoom}
	svc := newService(t, repo)
	if _, err := svc.Sflctl(context.Background(), application.SflctlIn{}); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	if err := svc.Ping(context.Background()); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}

// open starts the program and returns the state and page token of its first screen.
func open(t *testing.T, svc *application.Service) (state, token string) {
	t.Helper()
	out, err := svc.Sflctl(context.Background(), application.SflctlIn{})
	if err != nil {
		t.Fatal(err)
	}
	return out.State, out.Sflctl.PageToken
}

func TestPage_ListFailureIsReturned(t *testing.T) {
	repo := &memRepo{rows: []domain.Customer{rec("C0001", "A")}}
	svc := newService(t, repo)
	_, token := open(t, svc)
	repo.listErr = errBoom
	if _, _, err := svc.Sflrec(context.Background(), application.SflrecIn{PageToken: token}); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	if _, _, err := svc.Sflrec(context.Background(), application.SflrecIn{PageToken: token, Rows: []application.PageRow{{Opt: "5", Cust: "C0001"}}}); err == nil {
		t.Fatal("state is empty: the call is a start, which reads the list and fails")
	}
}

func TestOptions_ChainFailureIsReturned(t *testing.T) {
	for _, opt := range []string{"2", "4", "5"} {
		repo := &memRepo{rows: []domain.Customer{rec("C0001", "A")}}
		svc := newService(t, repo)
		state, token := open(t, svc)
		repo.getErr = errBoom
		_, _, err := svc.Sflrec(context.Background(), application.SflrecIn{State: state, PageToken: token,
			Rows: []application.PageRow{{Opt: opt, Cust: "C0001"}}})
		if !errors.Is(err, errBoom) {
			t.Fatalf("option %s: %v", opt, err)
		}
	}
}

func TestOptions_RowsWithOtherOptionsAreIgnored(t *testing.T) {
	repo := &memRepo{rows: []domain.Customer{rec("C0001", "A")}}
	svc := newService(t, repo)
	state, token := open(t, svc)
	_, out, err := svc.Sflrec(context.Background(), application.SflrecIn{State: state, PageToken: token,
		Rows: []application.PageRow{{Opt: " ", Cust: "C0001"}}})
	if err != nil || out.Next != application.NextSflctl {
		t.Fatalf("%+v %v", out, err)
	}
}

// changeScreen opens the change screen of the only customer and returns its state.
func changeScreen(t *testing.T, svc *application.Service) string {
	t.Helper()
	state, token := open(t, svc)
	_, out, err := svc.Sflrec(context.Background(), application.SflrecIn{State: state, PageToken: token,
		Rows: []application.PageRow{{Opt: "2", Cust: "C0001"}}})
	if err != nil || out.Next != application.NextDtlrec {
		t.Fatalf("%+v %v", out, err)
	}
	return out.State
}

func fields() map[string]string { return map[string]string{"d1name": "New", "d1cnty": "Y"} }

func TestChange_WriteAndConflictReadFailuresAreReturned(t *testing.T) {
	repo := &memRepo{rows: []domain.Customer{rec("C0001", "A")}}
	svc := newService(t, repo)
	state := changeScreen(t, svc)
	repo.updateErr = errBoom
	_, err := svc.Dtlrec(context.Background(), application.KeyIn{State: state, Fields: fields()})
	if !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	repo.updateErr, repo.updateMiss = nil, true
	repo.getErr, repo.getFailsAt = errBoom, repo.gets+1
	_, err = svc.Dtlrec(context.Background(), application.KeyIn{State: state, Fields: fields()})
	if !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}

func TestChange_SavesAndReturnsToTheList(t *testing.T) {
	repo := &memRepo{rows: []domain.Customer{rec("C0001", "A")}}
	svc := newService(t, repo)
	state := changeScreen(t, svc)
	out, err := svc.Dtlrec(context.Background(), application.KeyIn{State: state, Fields: fields()})
	if err != nil || out.Next != application.NextSflctl {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestDelete_WriteAndConflictReadFailuresAreReturned(t *testing.T) {
	repo := &memRepo{rows: []domain.Customer{rec("C0001", "A")}}
	svc := newService(t, repo)
	state, token := open(t, svc)
	_, out, err := svc.Sflrec(context.Background(), application.SflrecIn{State: state, PageToken: token,
		Rows: []application.PageRow{{Opt: "4", Cust: "C0001"}}})
	if err != nil || out.Next != application.NextDltrec {
		t.Fatalf("%+v %v", out, err)
	}
	repo.updateErr = errBoom
	if _, err := svc.Dltrec(context.Background(), application.KeyIn{State: out.State, Fields: map[string]string{"d2conf": "Y"}}); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	repo.updateErr, repo.updateMiss = nil, true
	repo.getErr, repo.getFailsAt = errBoom, repo.gets+1
	if _, err := svc.Dltrec(context.Background(), application.KeyIn{State: out.State, Fields: map[string]string{"d2conf": "Y"}}); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
}

func TestAdd_CheckAndWriteFailuresAreReturned(t *testing.T) {
	repo := &memRepo{rows: []domain.Customer{rec("C0001", "A")}}
	svc := newService(t, repo)
	state, _ := open(t, svc)
	out, err := svc.Sflctl(context.Background(), application.SflctlIn{State: state, Key: application.KeyCF06})
	if err != nil || out.Next != application.NextDtlrec {
		t.Fatalf("%+v %v", out, err)
	}
	in := application.KeyIn{Key: application.KeyEnter, State: out.State,
		Fields: map[string]string{"d1cust": "C0002", "d1name": "N", "d1cnty": "C"}}
	repo.getErr = errBoom
	if _, err := svc.Dtlrec(context.Background(), in); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	repo.getErr, repo.insertErr = nil, errBoom
	if _, err := svc.Dtlrec(context.Background(), in); !errors.Is(err, errBoom) {
		t.Fatal(err)
	}
	repo.insertErr = nil
	done, err := svc.Dtlrec(context.Background(), in)
	if err != nil || done.Next != application.NextSflctl || len(repo.inserted) != 1 {
		t.Fatalf("%+v %v", done, err)
	}
	c := repo.inserted[0]
	if c.Cust != "C0002" || c.Stat != "" || c.ChUs != "TESTUSER" || c.CrDt.Plain() != "123199" || c.ChDt.Cmp(c.CrDt) != 0 {
		t.Fatalf("UDATE on 31 December 1999 is 123199: %+v", c)
	}
}

func TestSeal_AStateWithAChangedTailIsRefused(t *testing.T) {
	repo := &memRepo{rows: []domain.Customer{rec("C0001", "A")}}
	svc := newService(t, repo)
	state, _ := open(t, svc)
	if _, err := svc.Sflctl(context.Background(), application.SflctlIn{State: state + "x"}); err == nil {
		t.Fatal("a state with a changed tail")
	}
}
