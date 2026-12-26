package db2access

import (
	"fmt"

	"github.com/RustLangLatam/cobolnum-go/ebcdic"
)

// ebcdicSpace is the blank of every EBCDIC code page.
const ebcdicSpace = 0x40

// CompareText orders two character values as the IBM i does under an EBCDIC CCSID:
// a COBOL SORT or comparison under the native collating sequence, and Db2 for i with
// the default sort sequence (*HEX). Both sides are encoded in the CCSID and their bytes
// compared, the shorter one padded with EBCDIC blanks, so "AB" and "AB " are equal, as
// in a fixed-width PIC X key. In EBCDIC lower case sorts before upper case, letters
// before digits, and 273 places national letters where 37 does not, so Go's own string
// order is not the host's.
//
// It returns -1, 0 or +1. Equal values return 0: a caller that sorts keeps their order
// with a stable sort, as the original's input produced it. A CCSID that is not an
// EBCDIC page cobolnum knows (0, 65535, Unicode, mixed) and a character the page cannot
// encode are errors, never a guessed order.
func CompareText(ccsid int, a, b string) (int, error) {
	cp, ok := ebcdic.Lookup(ccsid)
	if !ok || cp.PassThrough() {
		return 0, fmt.Errorf("db2access: CCSID %d is not an EBCDIC code page known to cobolnum, so its collation is not known", ccsid)
	}
	cp = cp.Strict()
	x, err := cp.Encode(a)
	if err != nil {
		return 0, fmt.Errorf("db2access: compare under CCSID %d: %w", ccsid, err)
	}
	y, err := cp.Encode(b)
	if err != nil {
		return 0, fmt.Errorf("db2access: compare under CCSID %d: %w", ccsid, err)
	}
	for i := 0; i < len(x) || i < len(y); i++ {
		p, q := byte(ebcdicSpace), byte(ebcdicSpace)
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			if p < q {
				return -1, nil
			}
			return 1, nil
		}
	}
	return 0, nil
}
