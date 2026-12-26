package application_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"milton_prism/core/services/nw510r/application"
	"milton_prism/core/services/nw510r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/screenstate"
)

// memRepo is an in-memory ports.Repository with an error to inject per method.
type memRepo struct {
	employees map[int32]string
	codes     map[string]string
	terr      map[int32][]string
	errs      map[string]error
	addDup    bool
	ghost     string
}

func (m *memRepo) fail(op string) error { return m.errs[op] }

func (m *memRepo) EmployeeLastName(_ context.Context, p int32) (string, bool, error) {
	n, ok := m.employees[p]
	return n, ok, m.fail("emp")
}
func (m *memRepo) Territories(_ context.Context, p int32) ([]string, error) {
	out := append([]string(nil), m.terr[p]...)
	if m.ghost != "" {
		out = append(out, m.ghost)
	}
	return out, m.fail("list")
}
func (m *memRepo) CodeDescription(_ context.Context, typ, code string) (string, bool, error) {
	d, ok := m.codes[typ+strings.TrimRight(code, " ")]
	return d, ok, m.fail("code")
}
func (m *memRepo) HasTerritory(_ context.Context, p int32, code string) (bool, error) {
	for _, c := range m.terr[p] {
		if c == strings.TrimRight(code, " ") {
			return true, m.fail("has")
		}
	}
	return false, m.fail("has")
}
func (m *memRepo) AddTerritory(_ context.Context, p int32, code string) error {
	if m.addDup {
		return domainerr.New(domainerr.AlreadyExists, "dup")
	}
	if err := m.fail("add"); err != nil {
		return err
	}
	m.terr[p] = append(m.terr[p], strings.TrimRight(code, " "))
	return nil
}
func (m *memRepo) RemoveTerritory(_ context.Context, p int32, code string) (bool, error) {
	if err := m.fail("remove"); err != nil {
		return false, err
	}
	if strings.TrimRight(code, " ") == m.ghost {
		return false, nil
	}
	for i, c := range m.terr[p] {
		if c == strings.TrimRight(code, " ") {
			m.terr[p] = append(m.terr[p][:i:i], m.terr[p][i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

func newSvc(t *testing.T, m *memRepo) *application.Service {
	t.Helper()
	d, err := os.ReadFile("../screens/nw510r.descriptor.json")
	require.NoError(t, err)
	cfg, err := screenstate.New([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	s, err := application.NewService(m, cfg, d)
	require.NoError(t, err)
	return s
}

func base() *memRepo {
	return &memRepo{
		employees: map[int32]string{99999: "Max"},
		codes:     map[string]string{"TER01581": "Westboro", "TER01730": "Bedford"},
		terr:      map[int32][]string{99999: {"01581"}},
		errs:      map[string]error{},
	}
}

func TestH1KeyAtTheFieldLimit(t *testing.T) {
	s := newSvc(t, base())
	o, err := s.Control(context.Background(), application.ControlInput{Pemp: 99999, Key: domain.KeyEnter})
	require.NoError(t, err)
	require.EqualValues(t, 99999, o.H1Key)
	require.Equal(t, "Max", strings.TrimRight(o.H1Name, " "))
	require.Len(t, o.H1Name, domain.NameLen)
	require.Len(t, o.MsgLin, domain.MsgLinLen)
}

func TestNewServiceRejectsABadDescriptor(t *testing.T) {
	cfg, _ := screenstate.New([]byte("0123456789abcdef0123456789abcdef"))
	_, err := application.NewService(base(), cfg, []byte("{"))
	require.Error(t, err)
	_, err = application.NewService(base(), cfg, []byte(`{"formats":[{"name":"SFLREC"}]}`))
	require.Error(t, err)
}

func TestInvalidKeysAreRefused(t *testing.T) {
	s := newSvc(t, base())
	ctx := context.Background()
	_, err := s.Control(ctx, application.ControlInput{Pemp: 1, Key: "CF99"})
	require.True(t, domainerr.Is(err, domainerr.InvalidArgument))
	_, err = s.Subfile(ctx, application.SubfileInput{Pemp: 1, Key: "ROLLUP"})
	require.True(t, domainerr.Is(err, domainerr.InvalidArgument))
	_, err = s.Add(ctx, application.AddInput{Pemp: 1, Key: domain.KeyCF06})
	require.True(t, domainerr.Is(err, domainerr.InvalidArgument))
}

// A record another job added between the CHAIN and the WRITE: ERRMSG 52, not a crash.
func TestDuplicateWriteRaceShowsAlreadyAssigned(t *testing.T) {
	m := base()
	s := newSvc(t, m)
	ctx := context.Background()
	st, err := s.Control(ctx, application.ControlInput{Pemp: 99999, Key: domain.KeyEnter})
	require.NoError(t, err)
	add, err := s.Control(ctx, application.ControlInput{Pemp: 99999, Key: domain.KeyCF06, State: st.State})
	require.NoError(t, err)
	m.addDup = true
	o, err := s.Add(ctx, application.AddInput{Pemp: 99999, Key: domain.KeyEnter, State: add.State, A1Code: "01730"})
	require.NoError(t, err)
	require.True(t, o.AlreadyAssigned)
	require.False(t, o.CodeNotFound)
	require.Equal(t, domain.ScreenAddrec, o.Next)
	require.Equal(t, "Already assigned", o.Message)
}

// Every port method's failure stops the call with its error (nothing is swallowed).
func TestPortErrorsPropagate(t *testing.T) {
	boom := domainerr.New(domainerr.Unavailable, "down")
	for _, op := range []string{"emp", "list", "code"} {
		m := base()
		m.errs[op] = boom
		_, err := newSvc(t, m).Control(context.Background(), application.ControlInput{Pemp: 99999, Key: domain.KeyEnter})
		require.True(t, errors.Is(err, boom), op)
	}
	for _, op := range []string{"code", "has", "add"} {
		m := base()
		s := newSvc(t, m)
		ctx := context.Background()
		st, err := s.Control(ctx, application.ControlInput{Pemp: 99999})
		require.NoError(t, err)
		add, err := s.Control(ctx, application.ControlInput{Pemp: 99999, Key: domain.KeyCF06, State: st.State})
		require.NoError(t, err)
		m.errs[op] = boom
		_, err = s.Add(ctx, application.AddInput{Pemp: 99999, Key: domain.KeyEnter, State: add.State, A1Code: "01730"})
		require.True(t, errors.Is(err, boom), op)
	}
	// cancel on ADDREC reloads: PRCOPT's delete and LODSFL's read can fail too
	m := base()
	s := newSvc(t, m)
	ctx := context.Background()
	st, err := s.Control(ctx, application.ControlInput{Pemp: 99999})
	require.NoError(t, err)
	p, err := s.Subfile(ctx, application.SubfileInput{Pemp: 99999, State: st.State, PageToken: st.PageToken})
	require.NoError(t, err)
	require.Len(t, p.Page.Rows, 1)
	m.errs["remove"] = boom
	_, err = s.Subfile(ctx, application.SubfileInput{Pemp: 99999, State: st.State, PageToken: st.PageToken,
		Rows: []domain.Row{{Opt: "4"}}})
	require.True(t, errors.Is(err, boom))
	_, err = s.Program(ctx, 99999)
	require.NoError(t, err)
	m.errs["list"] = boom
	_, err = s.Program(ctx, 99999)
	require.True(t, errors.Is(err, boom))
}

// A territory another job already removed: CHAIN finds nothing, no DELETE, no message (N92).
func TestRemoveOfAMissingRecordSaysNothing(t *testing.T) {
	m := base()
	m.terr[99999] = nil
	m.ghost = "01581" // listed by READE, gone by the time of the CHAIN
	s := newSvc(t, m)
	ctx := context.Background()
	st, err := s.Control(ctx, application.ControlInput{Pemp: 99999})
	require.NoError(t, err)
	o, err := s.Subfile(ctx, application.SubfileInput{Pemp: 99999, State: st.State, PageToken: st.PageToken,
		Rows: []domain.Row{{Opt: "4"}}})
	require.NoError(t, err)
	require.Empty(t, o.Message)
	require.Len(t, o.Page.Rows, 1)
}

func TestMoreRowsThanThePageIsInvalid(t *testing.T) {
	s := newSvc(t, base())
	st, err := s.Control(context.Background(), application.ControlInput{Pemp: 99999})
	require.NoError(t, err)
	_, err = s.Subfile(context.Background(), application.SubfileInput{Pemp: 99999, State: st.State, PageToken: st.PageToken,
		Rows: []domain.Row{{Opt: "4"}, {Opt: "4"}}})
	require.True(t, domainerr.Is(err, domainerr.InvalidArgument))
}
