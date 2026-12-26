package application_test

import (
	"errors"
	"testing"

	"github.com/RustLangLatam/cobolnum-go"
	"github.com/stretchr/testify/require"

	"milton_prism/pkg/rpgops"
)

func pic(t *testing.T, digits, scale int) cobolnum.Pic {
	t.Helper()
	p, err := rpgops.NewPic(digits, scale)
	require.NoError(t, err)
	return p
}

func num(t *testing.T, p cobolnum.Pic, s string) cobolnum.Num {
	t.Helper()
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	require.NoError(t, err)
	return d.Num()
}

// PEMP and H1KEY are 5,0 (Z-ADD PEMP H1KEY); RRN is 4,0 (Z-ADD 0 RRN, ADD 1 RRN).
func TestPempAndH1KeyLimits(t *testing.T) {
	p := pic(t, 5, 0)
	for _, s := range []string{"99999", "-99999", "0", "1"} {
		r, err := rpgops.ZAdd(p, num(t, p, s), false)
		require.NoError(t, err)
		require.False(t, r.Overflow)
		require.Equal(t, s, r.Plain())
	}
	// 99999 ADD 1 into 5,0 stores 00000: the high-order digit is lost, no error.
	r, err := rpgops.Add(p, num(t, p, "99999"), num(t, p, "1"), false)
	require.NoError(t, err)
	require.True(t, r.Overflow)
	require.Equal(t, "0", r.Plain())
}

func TestRRNCounter(t *testing.T) {
	p := pic(t, 4, 0)
	r, err := rpgops.ZAdd(p, num(t, p, "0"), false)
	require.NoError(t, err)
	for i := 0; i < 12; i++ {
		r, err = rpgops.Add(p, r.Num(), num(t, p, "1"), false)
		require.NoError(t, err)
	}
	require.Equal(t, "12", r.Plain())
	r, err = rpgops.Add(p, num(t, p, "9999"), num(t, p, "1"), false)
	require.NoError(t, err)
	require.True(t, r.Overflow)
	require.Equal(t, "0", r.Plain())
	require.Zero(t, r.Cmp(mustDec(t, p, "0")))
}

func mustDec(t *testing.T, p cobolnum.Pic, s string) cobolnum.Dec {
	t.Helper()
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	require.NoError(t, err)
	return d
}

func TestDecimalsBeyondTheFieldAndHalfAdjust(t *testing.T) {
	wide := pic(t, 7, 3)
	p2 := pic(t, 5, 2)
	r, err := rpgops.ZAdd(p2, num(t, wide, "12.349"), false)
	require.NoError(t, err)
	require.Equal(t, "12.34", r.Plain())
	r, err = rpgops.ZAdd(p2, num(t, wide, "-0.005"), true)
	require.NoError(t, err)
	require.Equal(t, "-0.01", r.Plain())
	r, err = rpgops.ZAdd(p2, num(t, wide, "-0.005"), false)
	require.NoError(t, err)
	require.Equal(t, "0.00", r.Plain())
}

func TestDivAndMvr(t *testing.T) {
	p5 := pic(t, 5, 0)
	p3 := pic(t, 3, 0)
	q, rem, err := rpgops.Div(p3, num(t, p5, "12345"), num(t, p5, "10"), false)
	require.NoError(t, err)
	require.Equal(t, "234", q.Plain())
	m, err := rpgops.Mvr(p3, rem)
	require.NoError(t, err)
	require.Equal(t, "5", m.Plain())

	q, rem, err = rpgops.Div(p3, num(t, p5, "-13"), num(t, p5, "4"), false)
	require.NoError(t, err)
	require.Equal(t, "-3", q.Plain())
	m, err = rpgops.Mvr(p3, rem)
	require.NoError(t, err)
	require.Equal(t, "-1", m.Plain())

	_, _, err = rpgops.Div(p3, num(t, p5, "7"), num(t, p5, "0"), false)
	require.True(t, errors.Is(err, rpgops.ErrDivideByZero))
}

func TestMultSubZSub(t *testing.T) {
	p := pic(t, 5, 0)
	r, err := rpgops.Mult(p, num(t, p, "300"), num(t, p, "400"), false) // 120000 into 5,0
	require.NoError(t, err)
	require.True(t, r.Overflow)
	require.Equal(t, "20000", r.Plain())
	r, err = rpgops.Sub(p, num(t, p, "5"), num(t, p, "8"), false)
	require.NoError(t, err)
	require.Equal(t, "-3", r.Plain())
	r, err = rpgops.ZSub(p, num(t, p, "12"), false)
	require.NoError(t, err)
	require.Equal(t, "-12", r.Plain())
}
