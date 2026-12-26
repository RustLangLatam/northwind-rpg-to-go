package application

import (
	"context"
	"fmt"
	"time"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw700r/domain"
	"milton_prism/core/services/nw700r/ports"
	"milton_prism/pkg/rpgops"
)

// program is the state of NW700R: its fields are global and static, as in RPG.
// Indicators are named values: record01 is the record-identifying indicator 01 of
// CUSMSTL2, levelL1 the control level L1, lastRecord LR; OF lives in the printer.
type program struct {
	printer *domain.Printer
	collate ports.TextCollator

	picCount cobolnum.Pic // CNTRY and TOTAL, 5,0
	picPage  cobolnum.Pic // PAGE, 4,0

	udate cobolnum.Dec // UDATE, 6,0
	page  cobolnum.Dec // PAGE
	cntry cobolnum.Dec // CNTRY
	total cobolnum.Dec // TOTAL
	one   cobolnum.Dec
	zero  cobolnum.Dec

	record01   bool
	levelL1    bool
	lastRecord bool

	current domain.Customer // the record's fields in place (the previous one at total time)
}

func newProgram(now time.Time, collate ports.TextCollator) (*program, error) {
	picCount, err := rpgops.NewPic(5, 0)
	if err != nil {
		return nil, err
	}
	picPage, err := rpgops.NewPic(4, 0)
	if err != nil {
		return nil, err
	}
	picDate, err := rpgops.NewPic(6, 0)
	if err != nil {
		return nil, err
	}
	// PORT-NOTE: [UDATE is taken as MMDDYY from the business clock] UDATE is the job date in the job's date format, which the repository does not carry; MMDDYY (month, day, two-digit year) is assumed, as the DDS comments of CUSMST use it. Unverified until a replay compares the printed report.
	udate, _, err := picDate.ParseDec(fmt.Sprintf("%02d%02d%02d", int(now.Month()), now.Day(), now.Year()%100), cobolnum.Truncation)
	if err != nil {
		return nil, err
	}
	one, _, err := picCount.ParseDec("1", cobolnum.Truncation)
	if err != nil {
		return nil, err
	}
	return &program{
		printer: domain.NewPrinter(), collate: collate,
		picCount: picCount, picPage: picPage,
		udate: udate, page: picPage.Zero(), cntry: picCount.Zero(), total: picCount.Zero(),
		one: one, zero: picCount.Zero(),
	}, nil
}

// run is the RPG cycle of NW700R, one explicit loop (ILE RPG Reference, program cycle).
func (p *program) run(ctx context.Context, customers []domain.Customer) error {
	next := 0
	haveRecord := false
	for firstCycle := true; ; firstCycle = false {
		if err := ctx.Err(); err != nil {
			return err
		}
		// (1) first cycle only: the output lines conditioned by 1P.
		if firstCycle {
			if err := p.headings(); err != nil {
				return err
			}
		}
		// (2) read the next primary record; at end of file LR and L1 go on.
		var rec domain.Customer
		more := next < len(customers)
		if more {
			rec = customers[next]
			next++
			p.record01 = true
		} else {
			p.lastRecord, p.levelL1 = true, true
		}
		// (3) control break on CMCNTY: the first record sets L1 and skips total time.
		skipTotals := false
		if more {
			if !haveRecord {
				p.levelL1, skipTotals = true, true
			} else {
				c, err := p.collate.Compare(p.current.Country, rec.Country)
				if err != nil {
					return domain.ErrTextNotInCCSID(err)
				}
				if c != 0 {
					p.levelL1 = true
				}
			}
		}
		// (4) total time, with the previous record's fields still in place.
		if !skipTotals {
			if p.levelL1 {
				if err := p.totalLevel1(); err != nil {
					return err
				}
			}
			if p.lastRecord {
				if err := p.totalLastRecord(); err != nil {
					return err
				}
			}
		}
		if p.lastRecord {
			return nil
		}
		// (5) overflow output: the headings conditioned by OF.
		if p.printer.Overflow() {
			if err := p.headings(); err != nil {
				return err
			}
			p.printer.ResetOverflow()
		}
		// (6) the new record's fields, detail calculations (indicator 01) and detail output.
		p.current, haveRecord = rec, true
		if p.record01 {
			if err := p.countRecord(); err != nil {
				return err
			}
			if err := p.detail(); err != nil {
				return err
			}
		}
		// (7) the record-identifying and level indicators go off.
		p.record01, p.levelL1 = false, false
	}
}

// countRecord is C 01 ADD 1 CNTRY 50 and C 01 ADD 1 TOTAL 50 (qrpgsrc/nw700r.rpg:15-16).
func (p *program) countRecord() error {
	c, err := rpgops.Add(p.picCount, p.cntry.Num(), p.one.Num(), false)
	if err != nil {
		return err
	}
	t, err := rpgops.Add(p.picCount, p.total.Num(), p.one.Num(), false)
	if err != nil {
		return err
	}
	p.cntry, p.total = c.Dec, t.Dec
	return nil
}

// headings prints the two H lines conditioned by 1P or OF (qrpgsrc/nw700r.rpg:17-29).
func (p *program) headings() error {
	pg, err := rpgops.Add(p.picPage, p.page.Num(), p.one.Num(), false)
	if err != nil {
		return err
	}
	// PORT-NOTE: [PAGE counts the headings printed, from 1] PAGE is taken as incremented each time the heading line that holds it prints; the first page is 1. Unverified until a replay compares the printed report.
	p.page = pg.Dec
	date, err := rpgops.EditC(p.udate, 'Y')
	if err != nil {
		return err
	}
	pageText, err := rpgops.EditC(p.page, 'Z')
	if err != nil {
		return err
	}
	// PORT-NOTE: [Edit code Y and Z of the O-spec follow the %EDITC table] The O-spec edit codes are assumed to follow the measured %EDITC rules (ILE RPG Reference); not measured for O-specs themselves.
	h1 := domain.NewLine()
	for _, f := range []struct {
		end, width int
		text       string
	}{
		{10, 8, date}, {40, 17, "NORTHWIND TRADERS"}, {70, 24, "CUSTOMER LIST BY COUNTRY"},
		{76, 4, "PAGE"}, {80, 4, pageText},
	} {
		if err := h1.Put(f.end, f.width, f.text); err != nil {
			return domain.ErrReportLayout(err)
		}
	}
	p.printer.Print(domain.Spacing{SpaceAfter: 2, SkipBefore: 1}, h1)

	h2 := domain.NewLine()
	for _, f := range []struct {
		end   int
		width int
		text  string
	}{{6, 4, "CUST"}, {20, 7, "COMPANY"}, {55, 4, "CITY"}, {75, 7, "COUNTRY"}, {78, 2, "ST"}} {
		if err := h2.Put(f.end, f.width, f.text); err != nil {
			return domain.ErrReportLayout(err)
		}
	}
	p.printer.Print(domain.Spacing{SpaceAfter: 2}, h2)
	return nil
}

// detail prints the D line conditioned by 01 (qrpgsrc/nw700r.rpg:30-36).
func (p *program) detail() error {
	l := domain.NewLine()
	for _, f := range []struct {
		end, width int
		text       string
	}{
		{6, domain.LenCustomer, p.current.Number}, {48, domain.LenName, p.current.Name},
		{64, domain.LenCity, p.current.City}, {80, domain.LenCountry, p.current.Country},
		{82, domain.LenStatus, p.current.Status},
	} {
		if err := l.Put(f.end, f.width, f.text); err != nil {
			return domain.ErrReportLayout(err)
		}
	}
	p.printer.Print(domain.Spacing{SpaceAfter: 1}, l)
	return nil
}

// totalLevel1 prints the T line of L1 (qrpgsrc/nw700r.rpg:37-39): CNTRY edited with Z,
// then blanked after (B), so the count starts at zero for the next country.
func (p *program) totalLevel1() error {
	text, err := rpgops.EditC(p.cntry, 'Z')
	if err != nil {
		return err
	}
	l := domain.NewLine()
	if err := l.Put(30, 20, "CUSTOMERS IN COUNTRY"); err != nil {
		return domain.ErrReportLayout(err)
	}
	if err := l.Put(40, 5, text); err != nil {
		return domain.ErrReportLayout(err)
	}
	p.printer.Print(domain.Spacing{SpaceBefore: 1, SpaceAfter: 2}, l)
	z, err := rpgops.ZAdd(p.picCount, p.zero.Num(), false)
	if err != nil {
		return err
	}
	p.cntry = z.Dec
	return nil
}

// totalLastRecord prints the T line of LR (qrpgsrc/nw700r.rpg:40-42).
func (p *program) totalLastRecord() error {
	text, err := rpgops.EditC(p.total, 'Z')
	if err != nil {
		return err
	}
	l := domain.NewLine()
	if err := l.Put(30, 15, "TOTAL CUSTOMERS"); err != nil {
		return domain.ErrReportLayout(err)
	}
	if err := l.Put(40, 5, text); err != nil {
		return domain.ErrReportLayout(err)
	}
	p.printer.Print(domain.Spacing{SpaceBefore: 1}, l)
	return nil
}
