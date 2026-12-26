package rpgops

import (
	"errors"
	"fmt"
)

// ErrIndicatorRange is an index the contract did not give for a resolved *IN(V) reference, or
// a range that is not one: the port's state differs from the analysis (a port defect, never a
// host behaviour).
var ErrIndicatorRange = errors.New("rpgops: indicator index outside the contract's range")

// IndicatorOffset is the indexed indicator rule (ADR-0076 amendment 2026-12-25). A resolved
// *IN(V) reference (a `// RPG INDEXED INDICATOR` comment of the contract) touches exactly the
// indicators first..last; the port holds them in one byte slice, first at index 0, as MOVEA
// does (MoveAIndicators), and *IN(V) is that slice at IndicatorOffset(V, first, last). An
// index outside 1-99 is ErrArray: the host stops with status 00121 (array index error), as it
// does for a MOVEA start outside the array (measured, cases MA4 and MA5); for *IN(V) itself
// *IN(0) and *IN(100) were measured on PUB400 (2026-12-25, status 00121; *IN(61) to *IN(70)
// set in a DO loop). An index in 1-99 but outside
// first..last, or a first..last that is not a range in 1-99, is ErrIndicatorRange.
func IndicatorOffset(index, first, last int) (int, error) {
	if first < 1 || last > 99 || first > last {
		return 0, fmt.Errorf("%w: %d to %d is not a range of *IN01 to *IN99", ErrIndicatorRange, first, last)
	}
	if index < 1 || index > 99 {
		return 0, fmt.Errorf("%w: *IN(%d)", ErrArray, index)
	}
	if index < first || index > last {
		return 0, fmt.Errorf("%w: *IN(%d) is not in %d to %d", ErrIndicatorRange, index, first, last)
	}
	return index - first, nil
}
