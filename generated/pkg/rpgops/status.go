package rpgops

import "errors"

// The data area statuses measured on PUB400 (IBM i 7.5, 2026-12-25,
// docs/evidence/pub400-dtaara-char-probe-2026-12-25/, part C). The data area itself is read
// and written through db2access (ReadCharDataArea, UpdateCharDataArea); these are what the
// RPG program gets when the operation is refused, so a port returns them where the program
// would stop, and an (E) extender port reads them back with Status.
var (
	// ErrDataAreaLength is status 00411: IN into a field whose length is not the area's (a
	// char(30) from a 40-byte area, measured). The field is left as it was (blank in the
	// probe). In a port it is the db2access shape error of the read (the area is not the
	// declared *CHAR or *LGL of that length).
	ErrDataAreaLength = errors.New("rpgops: data area IN into a field of another length (status 00411)")
	// ErrDataAreaNotLocked is status 00412: OUT with no IN *LOCK before it. The area is left
	// unchanged (measured), so a port makes no data area call for that OUT.
	ErrDataAreaNotLocked = errors.New("rpgops: data area OUT without IN *LOCK (status 00412)")
)

// statuses maps each rpgops error that stands for a host status to that status
// (testdata/statuses.json, shared with the Java RpgException.Kind.status).
var statuses = []struct {
	err    error
	status int
}{
	{ErrArray, 121},
	{ErrDivideByZero, 102},
	{ErrDecimalData, 907},
	{ErrDataAreaLength, 411},
	{ErrDataAreaNotLocked, 412},
}

// Status is the RPG status (%STATUS) the host sets for err: 121 for ErrArray (array index
// out of range, *IN(0) and *IN(100) measured), 102 for ErrDivideByZero, 907 for
// ErrDecimalData, 411 for ErrDataAreaLength and 412 for ErrDataAreaNotLocked. It is 0 for
// nil and for an error with no host status (a port defect such as ErrIndicatorRange, or an
// error of another package), which an (E) extender port must not turn into a status.
func Status(err error) int {
	for _, s := range statuses {
		if errors.Is(err, s.err) {
			return s.status
		}
	}
	return 0
}
