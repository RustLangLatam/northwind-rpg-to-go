package db2access

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RustLangLatam/cobolnum-go/ebcdic"
)

// CharDataArea names an IBM i *DTAARA of type *CHAR, or *LGL when Logical is set: the text an
// RPG program reads with IN and writes with OUT through *DTAARA DEFINE (ADR-0076 amendment
// 2026-12-25), such as a company name every program prints. Length is the declared length
// (CRTDTAARA LEN, 1 to 2000 for *CHAR, 1 for *LGL); the host's type and length are checked
// against it before every use, so a field read from a longer or shorter area is refused, not
// cut. The names are IBM i system names, as for DataArea.
type CharDataArea struct {
	Library, Name string
	Length        int
	Logical       bool
}

// MaxCharDataAreaLength is the largest *CHAR data area (CRTDTAARA LEN(2000)).
const MaxCharDataAreaLength = 2000

func (a CharDataArea) obj() string { return a.Library + "/" + a.Name }

func (a CharDataArea) typeName() string {
	if a.Logical {
		return "*LGL"
	}
	return "*CHAR"
}

// validCharDataArea checks and normalises the declaration; it is the injection guard of the
// object names.
func validCharDataArea(a CharDataArea) (CharDataArea, error) {
	a.Library, a.Name = strings.ToUpper(a.Library), strings.ToUpper(a.Name)
	if !validLibrary(a.Library) || !validLibrary(a.Name) {
		return a, fmt.Errorf("db2access: a data area library and name must be IBM i system names (A-Z, 0-9, $, #, @, _; at most 10; not starting with a digit)")
	}
	switch {
	case a.Logical && a.Length != 1:
		return a, fmt.Errorf("db2access: a *LGL data area has length 1")
	case a.Length < 1 || a.Length > MaxCharDataAreaLength:
		return a, fmt.Errorf("db2access: a *CHAR data area has a length of 1 to %d", MaxCharDataAreaLength)
	}
	return a, nil
}

// ErrDataAreaShape is returned (wrapped) when the host's *CHAR or *LGL area is not the declared
// type and length. For RPG IN into a field of the declared length that is status 00411, the
// field left as it was (measured on PUB400 2026-12-25 with a char(30) from a 40-byte area;
// rpgops.ErrDataAreaLength). A missing area is another error.
var ErrDataAreaShape = errors.New("db2access: the data area is not the declared type and length")

// dataAreaVariantChars are the printable ASCII characters whose EBCDIC byte differs between
// single-byte code pages (the tilde is X'A1' in CCSIDs 37 and 500 and X'59' in 273).
const dataAreaVariantChars = `~[]{}|!@#$\^`

// dataAreaText is the guard of a data area value: a CHAR with no CCSID clause, so it takes
// the job CCSID, which is what CHGDTAARA converts its CL text with.
var dataAreaText = mustColumn("DATA_AREA_VALUE", "CHAR(2000)")

func mustColumn(name, typ string) Column {
	c, err := ParseColumn(name, typ)
	if err != nil {
		panic(err)
	}
	return c
}

// charValue checks a value to write: at most Length single-byte printable characters (blank
// to tilde), '0' or '1' for *LGL (the host refuses anything else with CPF1026 and leaves the
// area unchanged, measured); it is padded with blanks to Length, as RPG OUT writes the whole
// field. Other bytes are refused rather than sent through the job's CCSID conversion
// unmeasured (a quote is doubled in the command, never refused).
//
// The CCSID rule: CHGDTAARA converts its CL text with the host job's CCSID (measured on PUB400
// 2026-12-25: '~' was stored as X'59' under CCSID 273, where 37 and 500 store X'A1'). So the
// bytes the area holds for a variant character (~ [ ] { } | ! @ # $ \ ^) are those of the job
// CCSID, jobCCSID (Config.CCSID, DB2_CCSID, which Open checks against the host). Under a
// single-byte EBCDIC jobCCSID the value must be one that CCSID can represent; with no
// declared CCSID (0) or a mixed one (930, 5035) the variant characters are refused, since the
// bytes they become are not known. An RPG program that reads the area under another CCSID
// sees other characters for those bytes: declare DB2_CCSID as the CCSID of the jobs that run
// the programs sharing the area.
func charValue(a CharDataArea, v string, jobCCSID int) (string, error) {
	if len(v) > a.Length {
		return "", fmt.Errorf("db2access: data area %s: the value is %d characters, the area %d", a.obj(), len(v), a.Length)
	}
	for i := 0; i < len(v); i++ {
		if v[i] < 0x20 || v[i] > 0x7e {
			return "", fmt.Errorf("db2access: data area %s: byte %d of the value is not a printable single-byte character", a.obj(), i+1)
		}
	}
	if a.Logical && v != "0" && v != "1" {
		return "", fmt.Errorf("db2access: data area %s: a *LGL value is '0' or '1' (the host refuses any other with CPF1026)", a.obj())
	}
	if strings.ContainsAny(v, dataAreaVariantChars) && !singleByteEBCDIC(jobCCSID) {
		return "", fmt.Errorf("db2access: data area %s: the value holds a variant character (~ [ ] { } | ! @ # $ \\ ^), whose byte depends on the job CCSID CHGDTAARA converts with; set DB2_CCSID to the host job's single-byte EBCDIC CCSID (one this runtime has a conversion table for) to write it", a.obj())
	}
	if err := dataAreaText.CheckTextFor(jobCCSID, v); err != nil {
		return "", fmt.Errorf("db2access: data area %s: %w", a.obj(), err)
	}
	return v + strings.Repeat(" ", a.Length-len(v)), nil
}

// singleByteEBCDIC reports a CCSID with a conversion table here that converts (not 65535).
func singleByteEBCDIC(id int) bool {
	cp, ok := ebcdic.Lookup(id)
	return ok && !cp.PassThrough()
}

// readCharDataArea reads the area, checks its type and length, and returns the value padded
// with blanks to Length (a host that drops trailing blanks gives the same text). Measured on
// PUB400: DATA_AREA_INFO keeps the trailing blanks, a blank area reads as blanks (not NULL or
// empty), and DECIMAL_POSITIONS is NULL for *CHAR and *LGL (only *DEC reads it).
func readCharDataArea(ctx context.Context, r runner, a CharDataArea, l limits) (string, error) {
	row, err := fetchDataArea(ctx, r, a.Library, a.Name, l)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(strings.TrimSpace(row.typ.String), a.typeName()) || row.length.Int64 != int64(a.Length) {
		return "", fmt.Errorf("%w: data area %s is not a %s of length %d as declared", ErrDataAreaShape, a.obj(), a.typeName(), a.Length)
	}
	v := row.val.String
	n := utf8.RuneCountInString(v) // the driver gives characters in UTF-8; Length counts characters
	if n > a.Length {
		return "", fmt.Errorf("db2access: data area %s: the host returned %d characters for a length of %d", a.obj(), n, a.Length)
	}
	return v + strings.Repeat(" ", a.Length-n), nil
}

// ReadCharDataArea is RPG IN without *LOCK on a *CHAR or *LGL data area: the value, exactly
// Length characters (blank padded), through QSYS2.DATA_AREA_INFO. It takes no lock. Data areas
// are outside commitment control: allowed inside or outside InTx, never part of a unit of work.
func (s *Store) ReadCharDataArea(ctx context.Context, a CharDataArea) (string, error) {
	a, err := validCharDataArea(a)
	if err != nil {
		return "", err
	}
	return readCharDataArea(ctx, s.db, a, s.lim)
}

// UpdateCharDataArea is IN *LOCK, the calculations, then OUT (or UNLOCK) of a *CHAR or *LGL
// data area, in one call: it pins one connection, takes ALCOBJ *EXCLRD waiting up to wait (at
// most MaxDataAreaWait), reads the value (Length characters, blank padded) and calls fn with it.
// When fn returns write true the new value (padded to Length, see charValue) is written with
// CHGDTAARA: that is OUT, and the call returns it; write false is UNLOCK, nothing is written and
// the call returns the value read. The lock is always released (DLCOBJ), also after an error
// from fn or a cancelled ctx; on the host both OUT and UNLOCK release it (measured). OUT writes
// the whole field: for a data structure every byte, the subfields fn did not change keeping
// what IN read (measured). A plain OUT with no IN *LOCK before it is not this call: the host
// refuses it with status 00412 and leaves the area unchanged (rpgops.ErrDataAreaNotLocked),
// so the port makes no data area call there.
//
// On an error the returned value is "": CHGDTAARA may nevertheless have been done on the host
// (the answer or the unlock lost). Data areas are outside commitment control: a later rollback
// does not undo the write. The lock protects against other copies of the port and RPG IN *LOCK,
// not against a program that changes the area without a lock (the known limit of
// IncrementDataArea).
func (s *Store) UpdateCharDataArea(ctx context.Context, a CharDataArea, wait time.Duration, fn func(old string) (value string, write bool, err error)) (string, error) {
	a, err := validCharDataArea(a)
	if err != nil {
		return "", err
	}
	if fn == nil {
		return "", fmt.Errorf("db2access: UpdateCharDataArea needs a function")
	}
	var out string
	err = s.withDataAreaLock(ctx, a.obj(), wait, func(conn *sql.Conn) error {
		old, err := readCharDataArea(ctx, conn, a, s.lim)
		if err != nil {
			return err
		}
		v, write, err := fn(old)
		if err != nil {
			return err
		}
		if !write {
			out = old
			return nil
		}
		if v, err = charValue(a, v, s.lim.jobCCSID); err != nil {
			return err
		}
		if _, err := cl(ctx, conn, "CHGDTAARA DTAARA("+a.obj()+") VALUE('"+strings.ReplaceAll(v, "'", "''")+"')", s.lim); err != nil {
			return err
		}
		out = v
		return nil
	})
	if err != nil {
		return "", err
	}
	return out, nil
}
