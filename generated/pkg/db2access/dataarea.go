package db2access

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// DataArea names an IBM i *DTAARA of type *DEC: the counter a migrated program shares
// with the programs that were not migrated (ADR-0060, amendment 2026-12-24). Digits and
// Scale are the declared length (LEN(7 0) is Digits 7, Scale 0); the host's value is
// checked against them before every use. The names are IBM i system names: A-Z, 0-9, $, #,
// @ and _, at most 10, the first not a digit; lower case is folded to upper case.
type DataArea struct {
	Library, Name string
	Digits, Scale int
}

// The length limits of a *DEC data area (24 digits, 9 decimals).
const (
	MaxDataAreaDigits = 24
	MaxDataAreaScale  = 9
	// MaxDataAreaWait caps the lock wait of IncrementDataArea: a caller that has to wait
	// longer is stuck behind a dead holder, and a pinned connection must not wait for minutes.
	MaxDataAreaWait = 60 * time.Second
)

// refusedSQLState is what QCMDEXC reports for ANY CL command that ran and failed (SQL0443,
// SQLCODE -443), whatever the CPF message: measured on PUB400 on 2026-12-25 for CPF1002
// (ALCOBJ of an area another job holds *EXCLRD), CPF1026 (a *LGL value other than '0' or
// '1'), CPF7310 and CPF2103 (docs/evidence/pub400-dtaara-char-probe-2026-12-25/). For ALCOBJ
// it proves only that the command ran and allocated nothing, which is all the lock path needs:
// a failed ALCOBJ holds nothing, so there is nothing to release. It does not say the area was
// busy: a missing area or a missing authority fails the same way (not measured). The CPF id is
// only in the driver's message text, which Classify never passes on, so no error of this
// package claims CPF1002. Any other failure of ALCOBJ (timeout, cancel, lost connection)
// leaves it unknown whether the host took the lock.
const refusedSQLState = "38501"

// ErrDataAreaOverflow is returned by IncrementDataArea when the next value needs more
// than Digits digits. Nothing is written.
var ErrDataAreaOverflow = errors.New("db2access: the data area is full: the next value does not fit its declared digits")

// The statements are the only SQL this file sends; the object names reach them through
// validDataArea, the number through formatDecimal, and never through caller text.
const (
	// qDataAreaInfo reads the value and the declared shape in one row (QSYS2.DATA_AREA_INFO,
	// IBM i 7.3 and later). The names are bound, not concatenated.
	qDataAreaInfo = "SELECT DATA_AREA_TYPE, LENGTH, DECIMAL_POSITIONS, DATA_AREA_VALUE FROM TABLE(QSYS2.DATA_AREA_INFO(DATA_AREA_NAME => CAST(? AS VARCHAR(10)), DATA_AREA_LIBRARY => CAST(? AS VARCHAR(10)))) AS D"
	// qCommand runs one CL command; the command text is bound.
	qCommand = "CALL QSYS2.QCMDEXC(?)"
)

// validDataArea checks and normalises the declaration; it is the injection guard.
func validDataArea(a DataArea) (DataArea, error) {
	a.Library, a.Name = strings.ToUpper(a.Library), strings.ToUpper(a.Name)
	if !validLibrary(a.Library) || !validLibrary(a.Name) { // the same system-name rule
		return a, errors.New("db2access: a data area library and name must be IBM i system names (A-Z, 0-9, $, #, @, _; at most 10; not starting with a digit)")
	}
	if a.Digits < 1 || a.Digits > MaxDataAreaDigits || a.Scale < 0 || a.Scale > MaxDataAreaScale || a.Scale > a.Digits {
		return a, fmt.Errorf("db2access: a *DEC data area has 1 to %d digits and 0 to %d decimals, not more than the digits", MaxDataAreaDigits, MaxDataAreaScale)
	}
	return a, nil
}

func (a DataArea) obj() string { return a.Library + "/" + a.Name }

// ReadDataArea returns the value of the data area as text with exactly Scale decimals
// (for example "42" or "42.50"), through QSYS2.DATA_AREA_INFO. It takes no lock: a read
// that must not race with an increment goes through IncrementDataArea. Data areas are
// not under commitment control, so it is allowed inside or outside InTx and is never
// part of a unit of work.
func (s *Store) ReadDataArea(ctx context.Context, a DataArea) (string, error) {
	a, err := validDataArea(a)
	if err != nil {
		return "", err
	}
	v, err := readDataArea(ctx, s.db, a, s.lim)
	if err != nil {
		return "", err
	}
	return formatDecimal(v, a.Scale), nil
}

// IncrementDataArea adds 1 to the data area and returns the new value, formatted to
// Scale decimals. It pins ONE connection (the object lock belongs to that server job),
// takes ALCOBJ *EXCLRD waiting up to wait (whole seconds, rounded up, at most
// MaxDataAreaWait; the statement timeout of that one command is extended by wait), reads the value
// with exact decimal arithmetic, writes it with CHGDTAARA and always releases the lock
// (DLCOBJ), also after an error or a cancelled ctx. Past Digits it fails with
// ErrDataAreaOverflow and writes nothing. If the unlock itself fails, or ALCOBJ failed in
// a way that does not prove the lock was refused, the connection is discarded so the host
// job, and with it the lock, ends.
//
// On any error the returned value is "": a number may nevertheless have been consumed on
// the host (CHGDTAARA done, the answer or the unlock lost), leaving a gap in the sequence;
// numbers are never reused.
//
// Data areas are outside commitment control: it is allowed outside InTx under every
// commit mode, and a later rollback of any unit of work does not undo it (numbers are
// never returned to the counter).
//
// Known limit: the lock protects against other copies of the port and against RPG
// IN *LOCK. It does not protect against an unmigrated program that does RTVDTAARA then
// CHGDTAARA without a lock (such as the CL NWCNXTC): the two steps are not atomic on the
// host. Only the customer's confirmation that no such writer exists makes the counter safe.
func (s *Store) IncrementDataArea(ctx context.Context, a DataArea, wait time.Duration) (next string, err error) {
	a, err = validDataArea(a)
	if err != nil {
		return "", err
	}
	err = s.withDataAreaLock(ctx, a.obj(), wait, func(conn *sql.Conn) error {
		next, err = s.bump(ctx, conn, a)
		return err
	})
	if err != nil {
		return "", err
	}
	return next, nil
}

// withDataAreaLock runs fn on ONE pinned connection while it holds ALCOBJ *EXCLRD on the data
// area obj (LIB/NAME, validated by the caller), waiting up to wait for the lock, and always
// releases it (DLCOBJ), also after an error or a cancelled ctx. If the unlock fails, or ALCOBJ
// failed in a way that does not prove the lock was refused, the connection is discarded so the
// host job, and with it the lock, ends.
func (s *Store) withDataAreaLock(ctx context.Context, obj string, wait time.Duration, fn func(*sql.Conn) error) (err error) {
	if wait < 0 || wait > MaxDataAreaWait {
		return fmt.Errorf("db2access: the data area lock wait must be between 0 and %s", MaxDataAreaWait)
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return Classify("data area", err)
	}
	defer conn.Close()

	secs := int((wait + time.Second - 1) / time.Second)
	allocLim := s.lim
	allocLim.timeout += time.Duration(secs) * time.Second // the host waits secs; the statement must outlive it
	_, lockErr := cl(ctx, conn, "ALCOBJ OBJ(("+obj+" *DTAARA *EXCLRD)) WAIT("+strconv.Itoa(secs)+")", allocLim)
	if lockErr != nil && lockRefused(lockErr) {
		return lockErr // the host answered: nothing is held
	}
	// An ALCOBJ that failed without a refusal may or may not have locked: always release.
	defer func() {
		if uerr := s.unlock(conn, obj); uerr != nil && lockErr == nil {
			err = errors.Join(err, uerr)
		}
	}()
	if lockErr != nil {
		return lockErr
	}
	return fn(conn)
}

// lockRefused reports that ALCOBJ ran and failed (SQLSTATE 38501, any CPF message): nothing was
// allocated. It is not a claim that the area was busy.
func lockRefused(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.ctxErr == nil && e.SQLState == refusedSQLState
}

// bump is the locked part: the caller holds the lock and releases it.
func (s *Store) bump(ctx context.Context, conn *sql.Conn, a DataArea) (string, error) {
	v, err := readDataArea(ctx, conn, a, s.lim)
	if err != nil {
		return "", err
	}
	unit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(a.Scale)), nil)
	next := new(big.Int).Add(v, unit)
	limit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(a.Digits)), nil)
	if new(big.Int).Abs(next).Cmp(limit) >= 0 {
		return "", ErrDataAreaOverflow
	}
	text := formatDecimal(next, a.Scale)
	if _, err := cl(ctx, conn, "CHGDTAARA DTAARA("+a.obj()+") VALUE("+text+")", s.lim); err != nil {
		return "", err
	}
	return text, nil
}

// unlock releases the lock with a context that outlives ctx. It runs only when the lock
// may be held (ALCOBJ succeeded or failed without a refusal), so a failed DLCOBJ drops the
// connection: ending the host job frees the lock.
func (s *Store) unlock(conn *sql.Conn, obj string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), s.lim.timeout)
	defer cancel()
	_, err := cl(ctx, conn, "DLCOBJ OBJ(("+obj+" *DTAARA *EXCLRD))", s.lim)
	if err != nil {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}
	return err
}

// cl runs one CL command built by this file from validated parts.
func cl(ctx context.Context, r runner, command string, l limits) (sql.Result, error) {
	ctx, cancel := l.bound(ctx)
	defer cancel()
	res, err := r.ExecContext(ctx, qCommand, command)
	return res, Classify("data area", err)
}

// dataAreaRow is the one DATA_AREA_INFO row of a data area, for any type.
type dataAreaRow struct {
	typ, val      sql.NullString
	length, scale sql.NullInt64
}

// fetchDataArea reads the DATA_AREA_INFO row of lib/name: exactly one, or an error.
func fetchDataArea(ctx context.Context, r runner, lib, name string, l limits) (dataAreaRow, error) {
	ctx, cancel := l.bound(ctx)
	defer cancel()
	var row dataAreaRow
	rows, err := r.QueryContext(ctx, qDataAreaInfo, name, lib)
	if err != nil {
		return row, Classify("data area", err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return row, Classify("data area", err)
		}
		return row, fmt.Errorf("db2access: data area %s/%s not found", lib, name)
	}
	if err := rows.Scan(&row.typ, &row.length, &row.scale, &row.val); err != nil {
		return row, Classify("data area", err)
	}
	if rows.Next() {
		return row, fmt.Errorf("db2access: data area %s/%s: the host returned more than one row", lib, name)
	}
	return row, rows.Err()
}

// readDataArea reads the area and checks it is a *DEC of the declared shape. The value
// comes back as the scaled integer (value * 10^Scale).
func readDataArea(ctx context.Context, r runner, a DataArea, l limits) (*big.Int, error) {
	row, err := fetchDataArea(ctx, r, a.Library, a.Name, l)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(row.typ.String), "*DEC") || row.length.Int64 != int64(a.Digits) || row.scale.Int64 != int64(a.Scale) {
		return nil, fmt.Errorf("db2access: data area %s is not a *DEC (%d %d) as declared", a.obj(), a.Digits, a.Scale)
	}
	v, err := parseDecimal(row.val.String, a.Scale, a.Digits)
	if err != nil {
		return nil, fmt.Errorf("db2access: data area %s: %w", a.obj(), err)
	}
	return v, nil
}

// parseDecimal reads "-12.50" into the scaled integer -1250; no float is involved. One
// optional sign, and the value must fit the declared digits.
func parseDecimal(s string, scale, digits int) (*big.Int, error) {
	s = strings.TrimSpace(s)
	neg := strings.HasPrefix(s, "-")
	if neg || strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	whole, frac, _ := strings.Cut(s, ".")
	if len(frac) > scale || whole == "" && frac == "" {
		return nil, errors.New("the value is not a decimal of the declared scale")
	}
	frac += strings.Repeat("0", scale-len(frac))
	v, ok := new(big.Int).SetString(whole+frac, 10)
	if !ok || strings.ContainsAny(whole+frac, "+- _") {
		return nil, errors.New("the value is not a decimal")
	}
	if v.Cmp(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)) >= 0 {
		return nil, errors.New("the value does not fit the declared digits")
	}
	if neg {
		v.Neg(v)
	}
	return v, nil
}

// formatDecimal renders the scaled integer with exactly scale decimals.
func formatDecimal(v *big.Int, scale int) string {
	digits := new(big.Int).Abs(v).String()
	if scale > 0 {
		digits = strings.Repeat("0", max(0, scale+1-len(digits))) + digits
		digits = digits[:len(digits)-scale] + "." + digits[len(digits)-scale:]
	}
	if v.Sign() < 0 {
		return "-" + digits
	}
	return digits
}
