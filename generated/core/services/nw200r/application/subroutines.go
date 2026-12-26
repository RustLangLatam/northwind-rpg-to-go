package application

import (
	"context"
	"strings"
	"unicode/utf8"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw200r/domain"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/rpgops"
	"milton_prism/pkg/screenstate"
)

// d1Input are the input-capable fields of DTLREC, in screen order.
var d1Input = []string{"d1emp", "d1lnam", "d1fnam", "d1titl", "d1crts", "d1bdat", "d1hdat", "d1addr",
	"d1city", "d1regn", "d1post", "d1cnty", "d1hphn", "d1ext", "d1rpto"}

var noteFields = [domain.NoteLines]string{"n01", "n02", "n03", "n04", "n05", "n06", "n07", "n08", "n09", "n10"}

func tooLong(name string, max int, v string) error {
	if utf8.RuneCountInString(v) > max {
		return domainerr.New(domainerr.InvalidArgument, name+" is at most "+int64Str(int64(max))+" characters")
	}
	return nil
}

func inRange(name string, v, max int64) error {
	if v < 0 || v > max {
		return domainerr.New(domainerr.InvalidArgument, name+" must be between 0 and "+int64Str(max))
	}
	return nil
}

// ---- screen rpcs -------------------------------------------------------------------

// Dtlrec is a key on DTLREC (the EXFMT of CHG1, ADD1 or DSPEMP).
func (s *Service) Dtlrec(ctx context.Context, in DtlIn) (*Result, error) {
	st, empty, err := s.openState(in.State)
	if err != nil {
		return nil, err
	}
	if empty {
		return s.startResult(ctx)
	}
	if err := validKey(in.Key, false); err != nil {
		return nil, err
	}
	for _, c := range []struct {
		name string
		v    int64
		max  int64
	}{{"d1emp", in.Emp, 99999}, {"d1bdat", in.BDat, 99999999}, {"d1hdat", in.HDat, 99999999}, {"d1rpto", in.RptTo, 99999}} {
		if err := inRange(c.name, c.v, c.max); err != nil {
			return nil, err
		}
	}
	for _, c := range []struct {
		name string
		max  int
		v    string
	}{{"d1lnam", domain.LenLnam, in.Lnam}, {"d1fnam", domain.LenFnam, in.Fnam}, {"d1titl", domain.LenTitl, in.Titl},
		{"d1crts", domain.LenCrts, in.Crts}, {"d1addr", domain.LenAddr, in.Addr}, {"d1city", domain.LenCity, in.City},
		{"d1regn", domain.LenRegn, in.Regn}, {"d1post", domain.LenPost, in.Post}, {"d1cnty", domain.LenCnty, in.Cnty},
		{"d1hphn", domain.LenHphn, in.Hphn}, {"d1ext", domain.LenExt, in.Ext}} {
		if err := tooLong(c.name, c.max, c.v); err != nil {
			return nil, err
		}
	}
	p := s.newProg(ctx, st)
	if p.st.Screen != FmtDtlrec {
		return nil, p.expect(FmtDtlrec, "")
	}
	fields := map[string]string{"d1emp": int64Str(in.Emp), "d1lnam": in.Lnam, "d1fnam": in.Fnam, "d1titl": in.Titl,
		"d1crts": in.Crts, "d1bdat": int64Str(in.BDat), "d1hdat": int64Str(in.HDat), "d1addr": in.Addr,
		"d1city": in.City, "d1regn": in.Regn, "d1post": in.Post, "d1cnty": in.Cnty, "d1hphn": in.Hphn,
		"d1ext": in.Ext, "d1rpto": int64Str(in.RptTo)}
	if err := p.readDtl(in.Key, fields); err != nil {
		return nil, err
	}
	switch p.st.Resume {
	case resChg1:
		err = p.chgRead(in.Key)
	case resAdd1:
		err = p.addRead(in.Key)
	case resDsp1:
		err = p.subDone() // DSPEMP ends after its EXFMT, whatever the key
	default:
		err = p.expect(FmtDtlrec, resChg1)
	}
	if err != nil {
		return nil, err
	}
	return p.result()
}

// Dltrec is a key on DLTREC.
func (s *Service) Dltrec(ctx context.Context, in DltIn) (*Result, error) {
	st, empty, err := s.openState(in.State)
	if err != nil {
		return nil, err
	}
	if empty {
		return s.startResult(ctx)
	}
	if err := validKey(in.Key, false); err != nil {
		return nil, err
	}
	if err := tooLong("d2conf", 1, in.Conf); err != nil {
		return nil, err
	}
	p := s.newProg(ctx, st)
	if err := p.expect(FmtDltrec, resDlt1); err != nil {
		return nil, err
	}
	dev, got, err := p.st.Dev.Receive(s.fmts[FmtDltrec], in.Key, map[string]string{"d2conf": in.Conf})
	p.st.Dev = dev
	if err != nil {
		return nil, p.refusal(err)
	}
	p.st.D2Conf = got["d2conf"]
	if err := p.dltRead(in.Key); err != nil {
		return nil, err
	}
	return p.result()
}

// Notrec is a key on NOTREC.
func (s *Service) Notrec(ctx context.Context, in NotIn) (*Result, error) {
	st, empty, err := s.openState(in.State)
	if err != nil {
		return nil, err
	}
	if empty {
		return s.startResult(ctx)
	}
	if err := validKey(in.Key, false); err != nil {
		return nil, err
	}
	fields := map[string]string{}
	for i, l := range in.Lines {
		if err := tooLong(noteFields[i], domain.LenNote, l); err != nil {
			return nil, err
		}
		fields[noteFields[i]] = l
	}
	p := s.newProg(ctx, st)
	if err := p.expect(FmtNotrec, resNot1); err != nil {
		return nil, err
	}
	dev, got, err := p.st.Dev.Receive(s.fmts[FmtNotrec], in.Key, fields)
	p.st.Dev = dev
	if err != nil {
		return nil, p.refusal(err)
	}
	p.st.Nte = make([]string, domain.NoteLines)
	for i, f := range noteFields {
		p.st.Nte[i] = got[f]
	}
	if err := p.notRead(in.Key); err != nil {
		return nil, err
	}
	return p.result()
}

// Resume goes on after the CALL 'NW510R' of option 9 returned.
func (s *Service) Resume(ctx context.Context, in ResumeIn) (*Result, error) {
	st, empty, err := s.openState(in.State)
	if err != nil {
		return nil, err
	}
	if empty {
		return nil, domainerr.New(domainerr.InvalidArgument, "screen_state is required: send the screen_state of the response that carried the call")
	}
	p := s.newProg(ctx, st)
	if err := p.expect("CALL", resCall); err != nil {
		return nil, err
	}
	r, err := rpgops.ZAdd(domain.PicEmp, cobolnum.FromInt64(int64(in.Pemp)), false) // PARM WEMP: WEMP = PEMP as handed back
	if err != nil {
		return nil, domainerr.Wrap(domainerr.InvalidArgument, "returned pemp is not a 5 digit number", err)
	}
	p.st.Wemp = r.Plain()
	if err := p.subDone(); err != nil {
		return nil, err
	}
	return p.result()
}

// ---- DTLREC plumbing --------------------------------------------------------------

func (p *prog) dtlValues() map[string]string {
	v := map[string]string{"d1mode": rtrim(p.st.D1Mode)}
	for k, x := range p.st.D1 {
		v[k] = x
	}
	return v
}

// showDtl is the write half of EXFMT DTLREC.
func (p *prog) showDtl(resume string) {
	p.st.Screen, p.st.Resume = FmtDtlrec, resume
	p.st.Dev = p.st.Dev.Wrote(FmtDtlrec, p.dtlValues())
}

// readDtl is the display station's read of DTLREC: protected fields keep the value they
// were shown with, the rest is upper-cased (no LC) and checked; the program's D1 fields
// take the result.
func (p *prog) readDtl(key string, fields map[string]string) error {
	w := p.st.Dev.Written[FmtDtlrec]
	if p.st.Ind.KeyProtected { // 40: D1EMP DSPATR(PR)
		fields["d1emp"] = w["d1emp"]
	}
	if p.st.Ind.AllProtected { // 41: every input field DSPATR(PR)
		for _, k := range d1Input {
			fields[k] = w[k]
		}
	}
	dev, got, err := p.st.Dev.Receive(p.svc.fmts[FmtDtlrec], key, fields)
	p.st.Dev = dev
	if err != nil {
		return p.refusal(err)
	}
	if p.st.D1 == nil {
		p.st.D1 = map[string]string{}
	}
	for _, k := range d1Input {
		if v, ok := got[k]; ok {
			p.st.D1[k] = v
		}
	}
	return nil
}

func (p *prog) setD1Msg(n int) error {
	v, err := movel(78, blank(78), domain.Msg(n))
	if err != nil {
		return err
	}
	p.st.D1["d1msg"] = rtrim(v)
	return nil
}

// movscr is MOVSCR: the record to the screen fields.
func (p *prog) movscr(rec domain.Employee) error {
	bd, err := domain.FileToScreenDate(rec.BDat)
	if err != nil {
		return err
	}
	hd, err := domain.FileToScreenDate(rec.HDat)
	if err != nil {
		return err
	}
	p.st.D1 = map[string]string{"d1emp": rec.Emp.Plain(), "d1lnam": rtrim(rec.Lnam), "d1fnam": rtrim(rec.Fnam),
		"d1titl": rtrim(rec.Titl), "d1crts": rtrim(rec.Crts), "d1bdat": bd.Plain(), "d1hdat": hd.Plain(),
		"d1addr": rtrim(rec.Addr), "d1city": rtrim(rec.City), "d1regn": rtrim(rec.Regn), "d1post": rtrim(rec.Post),
		"d1cnty": rtrim(rec.Cnty), "d1hphn": rtrim(rec.Hphn), "d1ext": rtrim(rec.Ext), "d1rpto": rec.RptTo.Plain(),
		"d1rpnm": "", "d1msg": ""}
	return nil
}

// clrscr is CLRSCR.
func (p *prog) clrscr() {
	p.st.D1 = map[string]string{"d1emp": "0", "d1lnam": "", "d1fnam": "", "d1titl": "", "d1crts": "", "d1bdat": "0",
		"d1hdat": "0", "d1addr": "", "d1city": "", "d1regn": "", "d1post": "", "d1cnty": "", "d1hphn": "", "d1ext": "",
		"d1rpto": "0", "d1rpnm": "", "d1msg": ""}
}

// movfil is MOVFIL: the screen fields into rec (dates MMDDYYYY to YYYYMMDD).
func (p *prog) movfil(rec domain.Employee) (domain.Employee, error) {
	d := p.st.D1
	bd, err := domain.Dec(domain.PicDate, d["d1bdat"])
	if err != nil {
		return rec, domainerr.Wrap(domainerr.InvalidArgument, "birth date is not a number", err)
	}
	hd, err := domain.Dec(domain.PicDate, d["d1hdat"])
	if err != nil {
		return rec, domainerr.Wrap(domainerr.InvalidArgument, "hire date is not a number", err)
	}
	rp, err := domain.Dec(domain.PicEmp, d["d1rpto"])
	if err != nil {
		return rec, domainerr.Wrap(domainerr.InvalidArgument, "reports to is not a number", err)
	}
	if rec.BDat, err = domain.ScreenToFileDate(bd); err != nil {
		return rec, err
	}
	if rec.HDat, err = domain.ScreenToFileDate(hd); err != nil {
		return rec, err
	}
	rec.RptTo = rp
	rec.Lnam, rec.Fnam, rec.Titl, rec.Crts = d["d1lnam"], d["d1fnam"], d["d1titl"], d["d1crts"]
	rec.Addr, rec.City, rec.Regn, rec.Post = d["d1addr"], d["d1city"], d["d1regn"], d["d1post"]
	rec.Cnty, rec.Hphn, rec.Ext = d["d1cnty"], d["d1hphn"], d["d1ext"]
	return rec, nil
}

// edtEmp is EDTEMP: field edits, with the error text in D1MSG and the indicators.
func (p *prog) edtEmp() error {
	i := &p.st.Ind
	i.InputError, i.EmpHighlight, i.LnamHighlight = false, false, false // SETOFF 50 51 52
	i.FnamHighlight, i.BirthHighlight, i.HireHighlight = false, false, false
	i.RptoHighlight = false
	d := p.st.D1
	d["d1rpnm"] = ""
	if isBlank(d["d1lnam"]) {
		i.InputError, i.LnamHighlight = true, true
		return p.setD1Msg(9)
	}
	if isBlank(d["d1fnam"]) {
		i.InputError, i.FnamHighlight = true, true
		return p.setD1Msg(9)
	}
	for _, c := range []struct {
		field string
		hi    *bool
	}{{"d1bdat", &i.BirthHighlight}, {"d1hdat", &i.HireHighlight}} {
		wmdy, err := domain.Dec(domain.PicDate, d[c.field])
		if err != nil {
			return domainerr.Wrap(domainerr.InvalidArgument, c.field+" is not a number", err)
		}
		if i.DateInvalid, err = domain.DateInvalid(wmdy); err != nil { // EXSR DATCHK
			return err
		}
		if i.DateInvalid {
			i.InputError, *c.hi = true, true
			return p.setD1Msg(10)
		}
	}
	rpto, err := domain.Dec(domain.PicEmp, d["d1rpto"])
	if err != nil {
		return domainerr.Wrap(domainerr.InvalidArgument, "d1rpto is not a number", err)
	}
	if rpto.Num().Cmp(cobolnum.FromInt64(0)) == 0 {
		return nil
	}
	rec, found, err := p.svc.repo.Get(p.ctx, rpto) // WRPT CHAIN EMPMST2
	if err != nil {
		return err
	}
	if !found {
		i.InputError, i.RptoHighlight = true, true
		return p.setD1Msg(1)
	}
	p.st.XLnam = rtrim(rec.Lnam)
	// PORT-NOTE: [CAT with a blank count drops the trailing blanks of factor 1] MOVEL XEMFNAM D1RPNM
	// then D1RPNM CAT XEMLNAM:1 D1RPNM gives "first last" cut to the 30 characters of D1RPNM. That
	// CAT removes the trailing blanks of factor 1 when a blank count is given is from the ILE RPG
	// reference and is unverified on the host here.
	name := rtrim(rec.Fnam) + " " + rec.Lnam
	if utf8.RuneCountInString(name) > 30 {
		name = string([]rune(name)[:30])
	}
	d["d1rpnm"] = rtrim(name)
	return nil
}

// ---- CHGEMP -----------------------------------------------------------------------

func (p *prog) chgEmp() (bool, error) {
	wemp, err := p.wemp()
	if err != nil {
		return false, err
	}
	rec, found, err := p.svc.repo.Get(p.ctx, wemp)
	if err != nil {
		return false, err
	}
	if !found {
		return false, p.msglin(1)
	}
	rec = trimmed(rec)
	im := imageOf(rec)
	p.st.Img = &im
	if p.st.D1Mode, err = movel(10, p.st.D1Mode, "CHANGE"); err != nil {
		return false, err
	}
	p.st.Ind.KeyProtected, p.st.Ind.AllProtected = true, false // SETON 40, SETOFF 41
	if err := p.movscr(rec); err != nil {
		return false, err
	}
	p.showDtl(resChg1)
	return true, nil
}

func (p *prog) chgRead(key string) error {
	p.st.D1["d1msg"] = "" // MOVE *BLANKS D1MSG
	if key == KeyCF12 || key == KeyCF03 {
		return p.subDone()
	}
	if err := p.edtEmp(); err != nil {
		return err
	}
	if p.st.Ind.InputError {
		p.showDtl(resChg1) // CABEQ CHG1
		return nil
	}
	if p.st.Img == nil {
		return domainerr.New(domainerr.InvalidArgument, "screen_state is not valid")
	}
	orig, err := p.st.Img.employee()
	if err != nil {
		return err
	}
	upd, err := p.movfil(orig)
	if err != nil {
		return err
	}
	// PORT-NOTE: [UPDATE is optimistic instead of holding the CHAIN lock across the screen] The RPG
	// keeps the record locked while DTLREC is up; a stateless rpc cannot, so the UPDATE only
	// writes when the record still equals the image shown. Otherwise nothing is written and the
	// record is shown again with the conflict message (the second job would wait on the 5250).
	ok, err := p.svc.repo.UpdateIfUnchanged(p.ctx, orig, trimmed(upd))
	if err != nil {
		return err
	}
	if ok {
		if err := p.msglin(2); err != nil {
			return err
		}
		return p.subDone()
	}
	cur, found, err := p.svc.repo.Get(p.ctx, orig.Emp)
	if err != nil {
		return err
	}
	if !found {
		if err := p.msglin(1); err != nil {
			return err
		}
		return p.subDone()
	}
	cur = trimmed(cur)
	im := imageOf(cur)
	p.st.Img = &im
	if err := p.movscr(cur); err != nil {
		return err
	}
	p.conflictMessage()
	p.showDtl(resChg1)
	return nil
}

func (p *prog) conflictMessage() {
	p.notice = screenstate.ConflictMessage
	if p.st.D1 != nil {
		msg := screenstate.ConflictMessage
		if utf8.RuneCountInString(msg) > 78 {
			msg = string([]rune(msg)[:78])
		}
		p.st.D1["d1msg"] = msg
	}
}

// ---- ADDEMP -----------------------------------------------------------------------

func (p *prog) addEmp() (bool, error) {
	var err error
	if p.st.D1Mode, err = movel(10, p.st.D1Mode, "ADD"); err != nil {
		return false, err
	}
	p.st.Ind.KeyProtected, p.st.Ind.AllProtected = false, false // SETOFF 40 41
	p.clrscr()
	hi, found, err := p.svc.repo.Highest(p.ctx) // *HIVAL SETGT, READP
	if err != nil {
		return false, err
	}
	if found {
		n, err := domain.NextEmployeeNumber(hi.Emp)
		if err != nil {
			return false, domainerr.Wrap(domainerr.Internal, "employee number cannot be computed", err)
		}
		p.st.D1["d1emp"] = n.Plain()
	} else {
		p.st.D1["d1emp"] = "1"
	}
	p.showDtl(resAdd1)
	return true, nil
}

func (p *prog) addRead(key string) error {
	p.st.D1["d1msg"] = ""
	if key == KeyCF12 || key == KeyCF03 {
		return p.subDone()
	}
	wemp, err := domain.Dec(domain.PicEmp, p.st.D1["d1emp"])
	if err != nil {
		return domainerr.Wrap(domainerr.InvalidArgument, "d1emp is not a number", err)
	}
	p.st.Wemp = wemp.Plain()
	_, found, err := p.svc.repo.Get(p.ctx, wemp)
	if err != nil {
		return err
	}
	if found {
		return p.numberUsed()
	}
	if err := p.edtEmp(); err != nil {
		return err
	}
	if p.st.Ind.InputError {
		p.showDtl(resAdd1)
		return nil
	}
	rec, err := p.movfil(domain.Employee{})
	if err != nil {
		return err
	}
	rec.Emp = wemp
	rec.Stat = "" // MOVE *BLANK EMSTAT
	if err := p.svc.repo.Insert(p.ctx, trimmed(rec)); err != nil {
		// PORT-NOTE: [A number taken between the CHAIN and the WRITE shows the "already used" screen] The
		// RPG would stop on a duplicate key at the WRITE; another job adding the same number in
		// that gap gets the same screen as the CHAIN check gives.
		if domainerr.Is(err, domainerr.AlreadyExists) {
			return p.numberUsed()
		}
		return err
	}
	if err := p.msglin(4); err != nil {
		return err
	}
	return p.subDone()
}

func (p *prog) numberUsed() error {
	p.st.Ind.InputError, p.st.Ind.EmpHighlight = true, true // SETON 50 51
	if err := p.setD1Msg(3); err != nil {
		return err
	}
	p.showDtl(resAdd1)
	return nil
}

// ---- DLTEMP -----------------------------------------------------------------------

func (p *prog) dltEmp() (bool, error) {
	wemp, err := p.wemp()
	if err != nil {
		return false, err
	}
	rec, found, err := p.svc.repo.Get(p.ctx, wemp)
	if err != nil {
		return false, err
	}
	if !found {
		return false, p.msglin(1)
	}
	rec = trimmed(rec)
	im := imageOf(rec)
	p.st.Img = &im
	p.showDlt(rec)
	return true, nil
}

func (p *prog) showDlt(rec domain.Employee) {
	p.st.D2Emp, p.st.D2Name, p.st.D2Conf = rec.Emp.Plain(), rtrim(rec.Lnam), "N"
	p.st.Screen, p.st.Resume = FmtDltrec, resDlt1
	p.st.Dev = p.st.Dev.Wrote(FmtDltrec, map[string]string{"d2emp": p.st.D2Emp, "d2name": p.st.D2Name, "d2conf": "N"})
}

func (p *prog) dltRead(key string) error {
	if key == KeyCF12 {
		return p.subDone()
	}
	// PORT-NOTE: [CF03 on DLTREC is declared by the display file but never tested] It acts as Enter.
	if p.st.D2Conf != "Y" {
		return p.subDone()
	}
	if p.st.Img == nil {
		return domainerr.New(domainerr.InvalidArgument, "screen_state is not valid")
	}
	orig, err := p.st.Img.employee()
	if err != nil {
		return err
	}
	ok, err := p.svc.repo.DeleteIfUnchanged(p.ctx, orig) // DELETE EMPMSTR, optimistic as the update
	if err != nil {
		return err
	}
	if ok {
		if err := p.msglin(5); err != nil {
			return err
		}
		return p.subDone()
	}
	cur, found, err := p.svc.repo.Get(p.ctx, orig.Emp)
	if err != nil {
		return err
	}
	if !found {
		if err := p.msglin(1); err != nil {
			return err
		}
		return p.subDone()
	}
	cur = trimmed(cur)
	im := imageOf(cur)
	p.st.Img = &im
	p.notice = screenstate.ConflictMessage
	p.showDlt(cur)
	return nil
}

// ---- DSPEMP -----------------------------------------------------------------------

func (p *prog) dspEmp() (bool, error) {
	wemp, err := p.wemp()
	if err != nil {
		return false, err
	}
	rec, found, err := p.svc.repo.Get(p.ctx, wemp)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil // IFEQ *OFF only: no message when the record is not found
	}
	rec = trimmed(rec)
	if p.st.D1Mode, err = movel(10, p.st.D1Mode, "DISPLAY"); err != nil {
		return false, err
	}
	p.st.Ind.KeyProtected, p.st.Ind.AllProtected = true, true // SETON 40 41
	if err := p.movscr(rec); err != nil {
		return false, err
	}
	p.showDtl(resDsp1)
	return true, nil
}

// ---- NOTES ------------------------------------------------------------------------

func (p *prog) notes() (bool, error) {
	wemp, err := p.wemp()
	if err != nil {
		return false, err
	}
	// PORT-NOTE: [A failed CHAIN to EMPMST2 leaves the name of the last employee read through it] The
	// RPG record buffer keeps its old contents when the CHAIN finds nothing, so N0NAME shows
	// that name; the sealed state carries XEMLNAM for it. Reproduced, not fixed.
	rec, found, err := p.svc.repo.Get(p.ctx, wemp)
	if err != nil {
		return false, err
	}
	if found {
		p.st.XLnam = rtrim(rec.Lnam)
	}
	p.st.N0Name = p.st.XLnam
	lines, err := p.svc.repo.Notes(p.ctx, wemp, domain.NoteLines)
	if err != nil {
		return false, err
	}
	p.st.Nte = make([]string, domain.NoteLines)
	for i, l := range lines {
		if i < domain.NoteLines {
			p.st.Nte[i] = rtrim(l.Text)
		}
	}
	p.st.Screen, p.st.Resume = FmtNotrec, resNot1
	v := map[string]string{"n0emp": wemp.Plain(), "n0name": p.st.N0Name}
	for i, f := range noteFields {
		v[f] = p.st.Nte[i]
	}
	p.st.Dev = p.st.Dev.Wrote(FmtNotrec, v)
	return true, nil
}

func (p *prog) notRead(key string) error {
	if key == KeyCF12 || key == KeyCF03 {
		return p.subDone()
	}
	wemp, err := p.wemp()
	if err != nil {
		return err
	}
	var lines []domain.Note
	for x := 1; x <= domain.NoteLines; x++ {
		text := p.st.Nte[x-1]
		if strings.Trim(text, " ") == "" {
			continue
		}
		seq, err := domain.NoteSequence(x) // X MULT 10 ENSEQ
		if err != nil {
			return domainerr.Wrap(domainerr.Internal, "note sequence cannot be computed", err)
		}
		lines = append(lines, domain.Note{Seq: seq, Text: rtrim(text)})
	}
	if err := p.svc.repo.ReplaceNotes(p.ctx, wemp, lines); err != nil {
		return err
	}
	if err := p.msglin(8); err != nil {
		return err
	}
	return p.subDone()
}

// ---- TERR -------------------------------------------------------------------------

func (p *prog) terr() (bool, error) {
	wemp, err := p.wemp()
	if err != nil {
		return false, err
	}
	n, err := domain.Int64(wemp)
	if err != nil {
		return false, domainerr.Wrap(domainerr.Internal, "employee number is not numeric", err)
	}
	p.st.Screen, p.st.Resume = "CALL", resCall
	p.call = &Call{Pemp: int32(n)}
	return true, nil
}
