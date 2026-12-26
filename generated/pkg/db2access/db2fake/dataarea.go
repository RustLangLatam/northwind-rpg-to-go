package db2fake

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Data areas (ADR-0060, amendment 2026-12-24; *CHAR and *LGL, ADR-0076 amendment 2026-12-25).
// The fake keeps *DEC, *CHAR and *LGL data areas in memory and
// answers the statements Store.ReadDataArea and Store.IncrementDataArea send: the
// QSYS2.DATA_AREA_INFO read and the QSYS2.QCMDEXC commands ALCOBJ, CHGDTAARA and DLCOBJ.
// The lock has the host's semantics: ALCOBJ *EXCLRD belongs to the connection (the server
// job) that took it, a second ALCOBJ waits up to WAIT seconds and then fails, a CHGDTAARA
// from another connection fails while the lock is held, DLCOBJ from a connection that does
// not hold it fails, and closing a connection (a job ending) releases its locks. Reading
// takes no lock, and a CHGDTAARA with no lock succeeds, as the unmigrated CL NWCNXTC does:
// the fake reproduces the known limit instead of hiding it. Data areas are outside
// commitment control: a rolled-back transaction does not undo them.

const (
	qDataAreaInfoPrefix = "SELECT DATA_AREA_TYPE, LENGTH, DECIMAL_POSITIONS, DATA_AREA_VALUE FROM TABLE(QSYS2.DATA_AREA_INFO("
	qCommandText        = "CALL QSYS2.QCMDEXC(?)"
)

var (
	reAlc = regexp.MustCompile(`^ALCOBJ OBJ\(\(([A-Z0-9$#@_]+/[A-Z0-9$#@_]+) \*DTAARA \*EXCLRD\)\) WAIT\((\d+)\)$`)
	reDlc = regexp.MustCompile(`^DLCOBJ OBJ\(\(([A-Z0-9$#@_]+/[A-Z0-9$#@_]+) \*DTAARA \*EXCLRD\)\)$`)
	reChg = regexp.MustCompile(`^CHGDTAARA DTAARA\(([A-Z0-9$#@_]+/[A-Z0-9$#@_]+)\) VALUE\((-?\d+(?:\.\d+)?)\)$`)
	// reChgText is CHGDTAARA of a *CHAR or *LGL area: a quoted value, quotes doubled.
	reChgText = regexp.MustCompile(`^CHGDTAARA DTAARA\(([A-Z0-9$#@_]+/[A-Z0-9$#@_]+)\) VALUE\('((?:[^']|'')*)'\)$`)
)

// errLockWait is CPF1002 (the object is held by another job) as the SQL layer reports it:
// SQLSTATE 38501, the same as any other failed CL command (PUB400 2026-12-25).
var errLockWait = DBError{SQLSTATE: "38501", SQLCODE: -443}

type dataArea struct {
	kind          string   // *DEC, *CHAR or *LGL
	digits, scale int      // *DEC; digits is the length of a *CHAR or *LGL
	value         *big.Int // *DEC: value * 10^scale
	text          string   // *CHAR, *LGL: exactly digits characters
	lock          chan struct{}
	owner         *conn
}

type dataAreas struct {
	mu        sync.Mutex
	areas     map[string]*dataArea
	changeFn  error
	allocFn   error // ALCOBJ takes the lock, then fails: the answer was lost
	releaseFn error // DLCOBJ fails and does not release
	onChange  func()
}

func areaKey(library, name string) string {
	return strings.ToUpper(library) + "/" + strings.ToUpper(name)
}

// DeclareDataArea creates a *DEC data area with the given length and initial value
// ("42", "-0.50"). It replaces an existing one.
func (f *Fake) DeclareDataArea(library, name string, digits, scale int, initial string) error {
	v, err := scaledOf(initial, scale)
	if err != nil {
		return err
	}
	if digits < 1 || scale < 0 || scale > digits || !fits(v, digits) {
		return fmt.Errorf("db2fake: data area %s: the length or the initial value is invalid", areaKey(library, name))
	}
	d := &f.st.da
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.areas == nil {
		d.areas = map[string]*dataArea{}
	}
	d.areas[areaKey(library, name)] = &dataArea{kind: "*DEC", digits: digits, scale: scale, value: v, lock: make(chan struct{}, 1)}
	return nil
}

// DeclareCharDataArea creates a *CHAR data area of the given length (a *LGL of length 1 when
// logical) holding initial, padded with blanks as CRTDTAARA VALUE pads it. It replaces an
// existing one.
func (f *Fake) DeclareCharDataArea(library, name string, length int, logical bool, initial string) error {
	if length < 1 || len(initial) > length || logical && (length != 1 || initial != "0" && initial != "1") {
		return fmt.Errorf("db2fake: data area %s: the length or the initial value is invalid", areaKey(library, name))
	}
	kind := "*CHAR"
	if logical {
		kind = "*LGL"
	}
	d := &f.st.da
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.areas == nil {
		d.areas = map[string]*dataArea{}
	}
	d.areas[areaKey(library, name)] = &dataArea{kind: kind, digits: length, text: initial + strings.Repeat(" ", length-len(initial)), lock: make(chan struct{}, 1)}
	return nil
}

// DataAreaValue is the stored value with the area's decimals; false when undeclared.
func (f *Fake) DataAreaValue(library, name string) (string, bool) {
	d := &f.st.da
	d.mu.Lock()
	defer d.mu.Unlock()
	a := d.areas[areaKey(library, name)]
	if a == nil {
		return "", false
	}
	if a.kind != "*DEC" {
		return a.text, true
	}
	return scaledText(a.value, a.scale), true
}

// DataAreaLocked reports whether any connection holds the area's lock.
func (f *Fake) DataAreaLocked(library, name string) bool {
	d := &f.st.da
	d.mu.Lock()
	defer d.mu.Unlock()
	a := d.areas[areaKey(library, name)]
	return a != nil && a.owner != nil
}

// HoldDataArea takes the lock as another job (an RPG program in IN *LOCK) and returns the
// release. It fails the test by panicking when the area is undeclared or already held.
func (f *Fake) HoldDataArea(library, name string) (release func()) {
	d := &f.st.da
	d.mu.Lock()
	a := d.areas[areaKey(library, name)]
	if a == nil || a.owner != nil {
		d.mu.Unlock()
		panic("db2fake: HoldDataArea on an undeclared or already held data area")
	}
	other := &conn{}
	a.owner = other
	a.lock <- struct{}{}
	d.mu.Unlock()
	return func() { _ = d.release(a, other) }
}

// FailDataAreaChange makes every CHGDTAARA fail with err (nil to stop).
func (f *Fake) FailDataAreaChange(err error) {
	f.st.da.mu.Lock()
	f.st.da.changeFn = err
	f.st.da.mu.Unlock()
}

// FailDataAreaAlloc makes ALCOBJ take the lock and then fail with err (the reply was lost
// on the wire); nil to stop.
func (f *Fake) FailDataAreaAlloc(err error) {
	f.st.da.mu.Lock()
	f.st.da.allocFn = err
	f.st.da.mu.Unlock()
}

// FailDataAreaRelease makes every DLCOBJ fail without releasing; nil to stop.
func (f *Fake) FailDataAreaRelease(err error) {
	f.st.da.mu.Lock()
	f.st.da.releaseFn = err
	f.st.da.mu.Unlock()
}

// OnDataAreaChange runs fn when a CHGDTAARA arrives, before it is applied; a test cancels
// the caller's context there to see the lock released anyway. nil to stop.
func (f *Fake) OnDataAreaChange(fn func()) {
	f.st.da.mu.Lock()
	f.st.da.onChange = fn
	f.st.da.mu.Unlock()
}

// release frees the lock if c holds it.
func (d *dataAreas) release(a *dataArea, c *conn) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if a.owner != c {
		return errLockWait
	}
	a.owner = nil
	<-a.lock
	return nil
}

// releaseAll is a job ending: every lock the connection holds goes with it.
func (d *dataAreas) releaseAll(c *conn) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range d.areas {
		if a.owner == c {
			a.owner = nil
			<-a.lock
		}
	}
}

func (d *dataAreas) get(key string) (*dataArea, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if a := d.areas[key]; a != nil {
		return a, nil
	}
	return nil, DBError{SQLSTATE: "38501", SQLCODE: -443} // CPF9801: object not found
}

// command runs one QCMDEXC command; it holds no state lock while it waits.
func (c *conn) command(ctx context.Context, args []driver.NamedValue) (driver.Result, error) {
	cmd, _ := args[0].Value.(string)
	c.st.mu.Lock()
	c.st.sqls = append(c.st.sqls, cmd)
	c.st.mu.Unlock()
	d := &c.st.da
	if m := reAlc.FindStringSubmatch(cmd); m != nil {
		a, err := d.get(m[1])
		if err != nil {
			return nil, err
		}
		secs, _ := strconv.Atoi(m[2])
		err = c.acquire(ctx, a, time.Duration(secs)*time.Second)
		d.mu.Lock()
		lost := d.allocFn
		d.mu.Unlock()
		if err == nil && lost != nil {
			err = lost
		}
		return driver.RowsAffected(0), err
	}
	if m := reDlc.FindStringSubmatch(cmd); m != nil {
		a, err := d.get(m[1])
		if err != nil {
			return nil, err
		}
		d.mu.Lock()
		failed := d.releaseFn
		d.mu.Unlock()
		if failed != nil {
			return nil, failed
		}
		return driver.RowsAffected(0), d.release(a, c)
	}
	if m := reChg.FindStringSubmatch(cmd); m != nil {
		return driver.RowsAffected(0), c.change(ctx, m[1], m[2], false)
	}
	if m := reChgText.FindStringSubmatch(cmd); m != nil {
		return driver.RowsAffected(0), c.change(ctx, m[1], strings.ReplaceAll(m[2], "''", "'"), true)
	}
	return nil, fmt.Errorf("db2fake: a CL command the fake does not interpret: %q", cmd)
}

func (c *conn) acquire(ctx context.Context, a *dataArea, wait time.Duration) error {
	d := &c.st.da
	take := func() bool {
		select {
		case a.lock <- struct{}{}:
			d.mu.Lock()
			a.owner = c
			d.mu.Unlock()
			return true
		default:
			return false
		}
	}
	d.mu.Lock()
	mine := a.owner == c
	d.mu.Unlock()
	if mine {
		return errors.New("db2fake: this connection already holds the lock: ALCOBJ twice is a bug in the caller")
	}
	if take() {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		select {
		case a.lock <- struct{}{}:
			d.mu.Lock()
			a.owner = c
			d.mu.Unlock()
			return nil
		case <-t.C:
			return errLockWait
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *conn) change(ctx context.Context, key, text string, quoted bool) error {
	d := &c.st.da
	d.mu.Lock()
	fn, injected := d.onChange, d.changeFn
	d.mu.Unlock()
	if fn != nil {
		fn()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if injected != nil {
		return injected
	}
	a, err := d.get(key)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if a.owner != nil && a.owner != c {
		return errLockWait // CHGDTAARA waits on the object lock of the other job
	}
	if quoted != (a.kind != "*DEC") || quoted && (len(text) > a.digits || a.kind == "*LGL" && text != "0" && text != "1") {
		return DBError{SQLSTATE: "38501", SQLCODE: -443} // CPF1062-like: the value does not match the type
	}
	if quoted {
		a.text = text + strings.Repeat(" ", a.digits-len(text))
		return nil
	}
	v, err := scaledOf(text, a.scale)
	if err != nil || !fits(v, a.digits) {
		return DBError{SQLSTATE: "22003", SQLCODE: -405}
	}
	a.value = v
	return nil
}

// dataAreaInfo answers the DATA_AREA_INFO read; args are the name and the library.
func (c *conn) dataAreaInfo(args []driver.NamedValue) (driver.Rows, error) {
	name, _ := args[0].Value.(string)
	lib, _ := args[1].Value.(string)
	a, err := c.st.da.get(areaKey(lib, name))
	if err != nil {
		return &rowset{cols: []string{"DATA_AREA_TYPE", "LENGTH", "DECIMAL_POSITIONS", "DATA_AREA_VALUE"}}, nil
	}
	c.st.da.mu.Lock()
	defer c.st.da.mu.Unlock()
	if a.kind != "*DEC" { // DECIMAL_POSITIONS is null for a *CHAR or *LGL area
		return &rowset{cols: []string{"DATA_AREA_TYPE", "LENGTH", "DECIMAL_POSITIONS", "DATA_AREA_VALUE"},
			data: [][]driver.Value{{a.kind, int64(a.digits), nil, a.text}}}, nil
	}
	return &rowset{cols: []string{"DATA_AREA_TYPE", "LENGTH", "DECIMAL_POSITIONS", "DATA_AREA_VALUE"},
		data: [][]driver.Value{{"*DEC", int64(a.digits), int64(a.scale), scaledText(a.value, a.scale)}}}, nil
}

// scaledOf parses "-12.5" at scale 2 into -1250; a longer fraction is an error.
func scaledOf(s string, scale int) (*big.Int, error) {
	neg := strings.HasPrefix(s, "-")
	whole, frac, _ := strings.Cut(strings.TrimPrefix(s, "-"), ".")
	if whole == "" && frac == "" || len(frac) > scale {
		return nil, fmt.Errorf("db2fake: %q is not a decimal of scale %d", s, scale)
	}
	v, ok := new(big.Int).SetString(whole+frac+strings.Repeat("0", scale-len(frac)), 10)
	if !ok || strings.ContainsAny(whole+frac, "+-_") {
		return nil, fmt.Errorf("db2fake: %q is not a decimal", s)
	}
	if neg {
		v.Neg(v)
	}
	return v, nil
}

func fits(v *big.Int, digits int) bool {
	return new(big.Int).Abs(v).Cmp(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)) < 0
}

func scaledText(v *big.Int, scale int) string {
	s := new(big.Int).Abs(v).String()
	if scale > 0 {
		s = strings.Repeat("0", max(0, scale+1-len(s))) + s
		s = s[:len(s)-scale] + "." + s[len(s)-scale:]
	}
	if v.Sign() < 0 {
		return "-" + s
	}
	return s
}
