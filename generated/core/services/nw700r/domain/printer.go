package domain

import (
	"errors"
	"fmt"
)

// Printer file QSYSPRT of NW700R (qrpgsrc/nw700r.rpg:12).
const (
	LineWidth = 132 // F 132
	// PORT-NOTE: [Page length 66 and overflow line 60 are the IBM i defaults, not read from the device file] The printer file's page size and overflow line are not in the repository; the QPRINT defaults of 66 lines and an overflow line of 60 are assumed. Unverified until a replay compares the printed report.
	PageLength   = 66
	OverflowLine = 60
)

// Record is one fixed-length print line of 132 characters, trailing blanks included.
// NewPage marks the first record of every page but the first (a form feed on print).
type Record struct {
	Text    string
	NewPage bool
}

// Spacing is the space and skip part of an O-spec line (columns 17 to 20).
type Spacing struct {
	SpaceBefore int // column 17
	SpaceAfter  int // column 18
	SkipBefore  int // columns 19-20: skip to this line before printing
}

// Line is a 132-column print line under construction.
type Line struct{ cells []rune }

// NewLine returns a blank line.
func NewLine() *Line {
	l := &Line{cells: make([]rune, LineWidth)}
	for i := range l.cells {
		l.cells[i] = ' '
	}
	return l
}

// ErrFieldPosition is returned when a field does not fit the line.
var ErrFieldPosition = errors.New("domain: a print field does not fit the 132-column line")

// Put places a field of width characters that ends in column end (1-based, the O-spec
// end position). The text is cut to width; a shorter text leaves the rest of the field
// blank. One character takes one column, as one EBCDIC byte does.
func (l *Line) Put(end, width int, text string) error {
	start := end - width + 1
	if width < 1 || start < 1 || end > LineWidth {
		return fmt.Errorf("%w: end %d, width %d", ErrFieldPosition, end, width)
	}
	i := start - 1
	for _, r := range text {
		if i >= end {
			break
		}
		l.cells[i] = r
		i++
	}
	return nil
}

// String is the whole line, 132 characters.
func (l *Line) String() string { return string(l.cells) }

// Printer is the page and line state of QSYSPRT and the records printed so far.
type Printer struct {
	records   []Record
	cursor    int  // line the next record prints on when it has no space before
	last      int  // line of the last record printed on this page, 0 on a fresh page
	pendingFF bool // the next record starts a new page
	overflow  bool // overflow indicator OF
}

// NewPrinter returns a printer at the top of its first page.
func NewPrinter() *Printer { return &Printer{cursor: 1} }

// Overflow reports the overflow indicator OF.
func (p *Printer) Overflow() bool { return p.overflow }

// ResetOverflow sets OF off, as the overflow output does once the headings are printed.
func (p *Printer) ResetOverflow() { p.overflow = false }

// Records returns the printed records.
func (p *Printer) Records() []Record { return append([]Record(nil), p.records...) }

// Print writes one line with its spacing. A skip to a line at or before the last
// printed one starts a new page. Printing on or past the overflow line sets OF.
//
// PORT-NOTE: [Overflow is set when a line prints on or after line 60] ILE RPG sets the overflow indicator when the overflow line is printed on or passed; the line counter model here (skip, space before and after, new page when a line would pass the page length) follows the RPG Reference but was not measured on IBM i. Unverified.
func (p *Printer) Print(sp Spacing, line *Line) {
	pos := p.cursor + sp.SpaceBefore
	if sp.SkipBefore > 0 {
		pos = sp.SkipBefore
		if pos <= p.last {
			p.newPage()
		}
	}
	if pos > PageLength {
		p.newPage()
		pos -= PageLength
	}
	for gap := pos - p.last - 1; gap > 0; gap-- {
		p.emit(NewLine().String())
	}
	p.emit(line.String())
	p.last = pos
	p.cursor = pos + sp.SpaceAfter
	if pos >= OverflowLine {
		p.overflow = true
	}
}

func (p *Printer) newPage() {
	p.pendingFF = true
	p.last = 0
}

func (p *Printer) emit(text string) {
	p.records = append(p.records, Record{Text: text, NewPage: p.pendingFF})
	p.pendingFF = false
}
