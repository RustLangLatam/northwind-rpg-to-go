package domain

import (
	"errors"

	"milton_prism/pkg/rpgops"
)

// Printer file QSYSPRT as the CL NW620C overrides it: PAGESIZE(66 132).
const (
	PageLines    = 66
	LineWidth    = 132
	OverflowLine = 60
)

// ErrLineWidth is returned when a field does not fit its record.
var ErrLineWidth = errors.New("domain: a printed field does not fit the 132-character record")

// Spacing is the space/skip entries of one O-spec record.
type Spacing struct {
	SkipBefore  int // skip to this line before printing; 0 = none
	SpaceBefore int
	SpaceAfter  int
}

type printed struct {
	page, line int
	text       []byte
}

// PORT-GAP: [Overflow line and page counter are assumed, not measured] The CL override sets only PAGESIZE(66 132); the overflow line is taken as 60 (the QSYSPRT default) and PAGE as 1 on the first page, +1 at each skip to line 1, none of which was measured on IBM i.
// PORT-GAP: [Spooled file is a text image, not an IBM i spool entry] Records are 132 characters with trailing blanks, form feed between pages; the SCS spool attributes (FORMTYPE INVOICE, HOLD *YES, LPI 6, CPI 10) are not reproduced.
// Spool is the print image of one printer file: records with their page and line, the
// page counter and the overflow indicator.
type Spool struct {
	page, head int
	overflow   bool
	records    []printed
}

// Empty reports that nothing was printed (no spooled file is produced then).
func (s *Spool) Empty() bool { return len(s.records) == 0 }

// Overflow is *INOF.
func (s *Spool) Overflow() bool { return s.overflow }

// SetOverflowOff is SETOFF OF.
func (s *Spool) SetOverflowOff() { s.overflow = false }

// Print applies the spacing before the record, builds it for the page it lands on, and
// applies the spacing after. A skip to a line not below the head, or a skip to line 1,
// starts a new page.
func (s *Spool) Print(sp Spacing, build func(page int) ([]byte, error)) error {
	if s.page == 0 {
		s.page, s.head = 1, 0
	}
	if sp.SkipBefore > 0 {
		if sp.SkipBefore > s.head {
			s.head = sp.SkipBefore
		} else if len(s.records) > 0 {
			s.page++
			s.head = sp.SkipBefore
		}
	}
	s.head += sp.SpaceBefore
	if s.head < 1 {
		s.head = 1
	}
	text, err := build(s.page)
	if err != nil {
		return err
	}
	if len(text) != LineWidth {
		return ErrLineWidth
	}
	s.records = append(s.records, printed{page: s.page, line: s.head, text: text})
	if s.head >= OverflowLine {
		s.overflow = true
	}
	s.head += sp.SpaceAfter
	return nil
}

// Bytes renders the spool: every page line by line (a line nothing was printed on is a
// blank record of 132 characters), each record ended by a newline, a form feed in front
// of the first record of every page after the first. Records keep their trailing blanks.
func (s *Spool) Bytes() ([]byte, error) {
	blank, err := rpgops.NewChar(LineWidth, "")
	if err != nil {
		return nil, err
	}
	var out []byte
	i := 0
	for page := 1; i < len(s.records); page++ {
		if page > 1 {
			out = append(out, '\f')
		}
		line := 1
		for i < len(s.records) && s.records[i].page == page {
			for ; line < s.records[i].line; line++ {
				out = append(out, blank.String()...)
				out = append(out, '\n')
			}
			out = append(out, s.records[i].text...)
			out = append(out, '\n')
			line++
			i++
		}
	}
	return out, nil
}
