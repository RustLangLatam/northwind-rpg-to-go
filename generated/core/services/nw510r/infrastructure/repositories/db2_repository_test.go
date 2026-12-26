package repositories_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"milton_prism/core/services/nw510r/infrastructure/repositories"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/db2access/db2fake"
	"milton_prism/pkg/db2access/ibmi"
)

type env struct {
	fake   *db2fake.Fake
	tables repositories.Tables
	repo   *repositories.DB2
	holder *svcruntime.Holder[*db2access.Store]
}

func newEnv(t *testing.T) *env {
	t.Helper()
	t.Setenv("DB2_HOST", "ibmi.example")
	t.Setenv("DB2_LIBRARY", "NWLIB")
	t.Setenv("DB2_USER", "NWUSER")
	t.Setenv("DB2_PASSWORD", "pw-for-tests")
	t.Setenv("DB2_COMMIT_MODE", "*CS")
	t.Setenv("DB2_CCSID", "273")
	cfg, err := db2access.ConfigFromEnv(os.Getenv)
	require.NoError(t, err)
	tables, err := repositories.NewTables("NWLIB")
	require.NoError(t, err)
	fake := db2fake.New()
	fake.Declare(tables.Empmst, tables.Codtbl, tables.Empter)
	fake.Journal(tables.Empter.Qualified(), true)
	fake.ShuffleUnordered(11)
	holder := &svcruntime.Holder[*db2access.Store]{}
	holder.Start(context.Background(), func(ctx context.Context) (*db2access.Store, error) {
		return db2access.Open(ctx, ibmi.Driver{Connect: fake.ConnectFunc()}, cfg, tables.Empter)
	}, time.Millisecond)
	t.Cleanup(func() { _ = holder.Close(context.Background()) })
	require.Eventually(t, func() bool { return holder.Ready(context.Background()) == nil }, 5*time.Second, time.Millisecond)
	return &env{fake: fake, tables: tables, repo: repositories.NewDB2(holder, tables), holder: holder}
}

func (e *env) seed(t *testing.T, tb db2access.Table, kv ...string) {
	t.Helper()
	var set []db2access.Assign
	for i := 0; i < len(kv); i += 2 {
		set = append(set, db2access.Assign{Column: kv[i], Value: kv[i+1]})
	}
	st, err := tb.Insert(set)
	require.NoError(t, err)
	require.NoError(t, e.fake.Seed(st))
}

func TestEmployeeLastName(t *testing.T) {
	e := newEnv(t)
	e.seed(t, e.tables.Empmst, "EMEMP#", "200", "EMLNAM", "Fuller")
	e.seed(t, e.tables.Empmst, "EMEMP#", "100", "EMLNAM", "Davolio")
	name, found, err := e.repo.EmployeeLastName(context.Background(), 100)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "Davolio", trim(name))
	_, found, err = e.repo.EmployeeLastName(context.Background(), 300)
	require.NoError(t, err)
	require.False(t, found)

	e.fake.FailQuery("NWLIB.EMPMST", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, _, err = e.repo.EmployeeLastName(context.Background(), 100)
	require.True(t, domainerr.Is(err, domainerr.Aborted), "%v", err)
}

func trim(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		s = s[:len(s)-1]
	}
	return s
}

func TestTerritoriesKeyedAndEBCDICOrder(t *testing.T) {
	e := newEnv(t)
	for _, r := range [][2]string{{"100", "1ST"}, {"200", "AAA"}, {"100", "ZZZ"}, {"100", "abc"}, {"100", "ABC"}, {"300", "QQQ"}} {
		e.seed(t, e.tables.Empter, "ETEMP#", r[0], "ETTERR", r[1])
	}
	got, err := e.repo.Territories(context.Background(), 100)
	require.NoError(t, err)
	var codes []string
	for _, g := range got {
		codes = append(codes, trim(g))
	}
	// EBCDIC: lower case before upper case, letters before digits; other keys never leak.
	require.Equal(t, []string{"abc", "ABC", "ZZZ", "1ST"}, codes)

	none, err := e.repo.Territories(context.Background(), 999)
	require.NoError(t, err)
	require.Empty(t, none)

	e.fake.FailQuery("NWLIB.EMPTER", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err = e.repo.Territories(context.Background(), 100)
	require.True(t, domainerr.Is(err, domainerr.Aborted), "%v", err)
}

func TestCodeDescriptionByTypeAndCode(t *testing.T) {
	e := newEnv(t)
	e.seed(t, e.tables.Codtbl, "CTTYPE", "REG", "CTCODE", "01581", "CTDESC", "A region")
	e.seed(t, e.tables.Codtbl, "CTTYPE", "TER", "CTCODE", "01581", "CTDESC", "Westboro")
	e.seed(t, e.tables.Codtbl, "CTTYPE", "TER", "CTCODE", "01730", "CTDESC", "Bedford")
	d, found, err := e.repo.CodeDescription(context.Background(), "TER", "01581")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "Westboro", trim(d))
	_, found, err = e.repo.CodeDescription(context.Background(), "TER", "99999")
	require.NoError(t, err)
	require.False(t, found)
	e.fake.FailQuery("NWLIB.CODTBL", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, _, err = e.repo.CodeDescription(context.Background(), "TER", "01581")
	require.Error(t, err)
}

func TestAddHasRemoveTerritory(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seed(t, e.tables.Empter, "ETEMP#", "200", "ETTERR", "01581")
	has, err := e.repo.HasTerritory(ctx, 100, "01581")
	require.NoError(t, err)
	require.False(t, has)

	require.NoError(t, e.repo.AddTerritory(ctx, 100, "01581"))
	has, err = e.repo.HasTerritory(ctx, 100, "01581")
	require.NoError(t, err)
	require.True(t, has)

	err = e.repo.AddTerritory(ctx, 100, "01581") // unique key ETEMP#, ETTERR
	require.True(t, domainerr.Is(err, domainerr.AlreadyExists), "%v", err)

	removed, err := e.repo.RemoveTerritory(ctx, 100, "01581")
	require.NoError(t, err)
	require.True(t, removed)
	removed, err = e.repo.RemoveTerritory(ctx, 100, "01581")
	require.NoError(t, err)
	require.False(t, removed)
	has, err = e.repo.HasTerritory(ctx, 200, "01581") // the other employee's row stays
	require.NoError(t, err)
	require.True(t, has)
}

func TestWriteErrors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// A character the host CCSID cannot represent is refused by the platform guard.
	err := e.repo.AddTerritory(ctx, 100, "€")
	require.True(t, domainerr.Is(err, domainerr.InvalidArgument), "%v", err)

	e.fake.FailExec(db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	err = e.repo.AddTerritory(ctx, 100, "01581")
	require.True(t, domainerr.Is(err, domainerr.Aborted), "%v", err)
	_, err = e.repo.RemoveTerritory(ctx, 100, "01581")
	require.Error(t, err)
	e.fake.FailExec(nil)

	e.fake.FailQuery("NWLIB.EMPTER", db2fake.DBError{SQLSTATE: "57033", SQLCODE: -913})
	_, err = e.repo.HasTerritory(ctx, 100, "01581")
	require.Error(t, err)
	require.Error(t, e.repo.Ping(ctx))
}

func TestPingAndDeadline(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.repo.Ping(context.Background()))
	e.fake.SetLatency(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := e.repo.Territories(ctx, 100)
	require.Error(t, err)
	require.True(t, errors.Is(err, context.DeadlineExceeded), "%v", err)
}

func TestStoreNotReady(t *testing.T) {
	tables, err := repositories.NewTables("NWLIB")
	require.NoError(t, err)
	repo := repositories.NewDB2(&svcruntime.Holder[*db2access.Store]{}, tables)
	_, err = repo.Territories(context.Background(), 1)
	require.True(t, errors.Is(err, svcruntime.ErrNotReady), "%v", err)
}
