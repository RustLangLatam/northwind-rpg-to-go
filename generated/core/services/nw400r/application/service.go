package application

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw400r/domain"
	"milton_prism/core/services/nw400r/ports"
	"milton_prism/core/shared/domainerr"
	"milton_prism/pkg/db2access"
	"milton_prism/pkg/rpgops"
	"milton_prism/pkg/screenstate"
)

// PORT-NOTE: [The next product number is read on the add screen and incremented only at the OUT site] On the 5250
// the data area NWNXTPRD stays locked (IN *LOCK) while the user types; a stateless call holds no lock, so the add
// screen shows what ReadDataArea returns and the single IncrementDataArea call runs after WRITE PRDMSTR (ADD 1 and OUT).
// Two jobs can be shown the same number while their screens are up, where the 5250 made the second one wait; the
// second WRITE then fails on the unique key of PRDMST (AlreadyExists) and consumes no number. Cancelling (UNLOCK)
// makes no data-area call. Not measured on IBM i.
//
// PORT-NOTE: [The change and delete screens write only when the record still equals the image shown] the 5250 keeps
// the CHAINed record locked while the screen is up; here no lock is held, UPDATE and DELETE carry the key and every
// column shown in their WHERE, and 0 rows shows the current record with screenstate.ConflictMessage.
//
// PORT-NOTE: [The list is PRDMST read by PMNAME in arrival order for equal names] PRDMSTL1 is a logical file over
// PRDMST keyed by PMNAME with no UNIQUE, FIFO, LIFO or FCFO; the port orders by PMNAME then the relative record
// number, which is the FIFO order of equal keys (unverified for this file). The READ cursor is the count of records
// read since SETLL, re-read on every call, so rows other jobs add or delete between two calls shift the next page.
//
// PORT-NOTE: [Messages replace each other as in the program] MSGLIN keeps the last MOVEL of the READC loop, and
// LODPAG's MSG(6) replaces it when no record is left to list, as in the source (qrpglesrc/nw400r.rpgle:92-96).
//
// PORT-NOTE: [Character fields are returned without their trailing blanks] the wire strings carry no padding;
// comparisons and writes keep the fixed-length blank-padded semantics of the columns.

// Service is program NW400R.
type Service struct {
	repo    ports.Products
	counter ports.ProductCounter
	seal    screenstate.Config
	formats map[string]screenstate.Format
	pricPic cobolnum.Pic // D1PRIC / S1PRIC / PMPRIC 9,2
}

// New builds the service; descriptor is the embedded screens/nw400r.descriptor.json.
func New(repo ports.Products, counter ports.ProductCounter, seal screenstate.Config, descriptor []byte) (*Service, error) {
	formats, err := screenstate.FormatsFromDescriptor(descriptor)
	if err != nil {
		return nil, err
	}
	for _, f := range []string{"SFLCTL", "SFLREC", "DTLREC", "DLTREC"} {
		if _, ok := formats[f]; !ok {
			return nil, errors.New("application: the screen descriptor has no format " + f)
		}
	}
	pic, err := rpgops.NewPic(9, 2)
	if err != nil {
		return nil, err
	}
	return &Service{repo: repo, counter: counter, seal: seal, formats: formats, pricPic: pic}, nil
}

// Ping checks the datastore (the readiness probe and the program rpc).
func (s *Service) Ping(ctx context.Context) error { return s.repo.Ping(ctx) }

// ---- state -------------------------------------------------------------------------

func (s *Service) open(sealed string) (*State, bool, error) {
	st, err := screenstate.Open[State](s.seal, sealed)
	switch {
	case err == nil:
		return &st, false, nil
	case errors.Is(err, screenstate.ErrEmpty):
		return &State{}, true, nil
	case errors.Is(err, screenstate.ErrKey):
		return nil, false, domainerr.Wrap(domainerr.Internal, "screen state key", err)
	}
	return nil, false, domainerr.Wrap(domainerr.InvalidArgument, "screen_state is not a state this service sealed, or was changed", err)
}

func (s *Service) sealState(st *State) (string, error) {
	out, err := screenstate.Seal(s.seal, *st)
	if err != nil {
		return "", domainerr.Wrap(domainerr.Internal, "seal screen state", err)
	}
	return out, nil
}

// refused turns a display-station refusal into a RefusedError carrying the new state.
func (s *Service) refused(st *State, err error) error {
	var r *screenstate.Refusal
	if !errors.As(err, &r) {
		return domainerr.Wrap(domainerr.Internal, "display station", err)
	}
	st.Dev = r.Device
	sealed, serr := s.sealState(st)
	if serr != nil {
		return serr
	}
	return &RefusedError{Refusal: r, Sealed: sealed}
}

func (s *Service) finish(st *State, o Outcome) (Outcome, error) {
	sealed, err := s.sealState(st)
	if err != nil {
		return Outcome{}, err
	}
	o.State = sealed
	return o, nil
}

func ended() Outcome { return Outcome{Next: NextReturn} } // SETON LR

// ---- the list: NEWPOS, LODPAG ---------------------------------------------------------

// start is the program's first lines: MOVE *BLANKS C1POS, EXSR NEWPOS, then MAIN writes
// FMT01 and the EXFMT of SFLCTL shows the first page.
func (s *Service) start(ctx context.Context, st *State) (Outcome, error) {
	st.C1pos = ""
	if err := s.newpos(ctx, st); err != nil {
		return Outcome{}, err
	}
	return s.showList(st)
}

// newpos is NEWPOS: SVPOS = C1POS, POSKEY = C1POS (MOVEL), SETLL, LODPAG.
func (s *Service) newpos(ctx context.Context, st *State) error {
	st.SvPos = st.C1pos
	st.PosKey = st.C1pos
	st.Cursor = 0
	return s.lodpag(ctx, st)
}

// lodpag is LODPAG: clear the subfile, read up to 12 records, set 34 on end of file, 32
// on, 31 when a row was loaded, else MSG(6).
func (s *Service) lodpag(ctx context.Context, st *State) error {
	st.Dev = st.Dev.Wrote("SFLREC", nil) // SFLCLR: the changed rows are gone
	rows, err := s.repo.Page(ctx, st.PosKey, st.Cursor, domain.PageSize)
	if err != nil {
		return err
	}
	st.PageStart = st.Cursor
	st.Cursor += len(rows)
	st.Ind34 = len(rows) < domain.PageSize // READ PRDMST1 90 hit end of file inside the loop
	if len(rows) == 0 {
		st.Msg = domain.MsgNoProducts
	}
	return nil
}

func (s *Service) showList(st *State) (Outcome, error) {
	tok, err := screenstate.Seal(s.seal, pageToken{PosKey: st.PosKey, Start: st.PageStart})
	if err != nil {
		return Outcome{}, domainerr.Wrap(domainerr.Internal, "seal page token", err)
	}
	msg := st.Msg
	st.Dev = st.Dev.Wrote("FMT01", map[string]string{"msglin": msg}).Wrote("SFLCTL", map[string]string{"c1pos": st.C1pos})
	st.Screen = ScreenList
	rows := st.Cursor - st.PageStart
	return s.finish(st, Outcome{Next: ScreenList, List: &ListScreen{
		Message: strings.TrimRight(msg, " "), C1pos: strings.TrimRight(st.C1pos, " "), PageToken: tok,
		Ind31: rows > 0, Ind32: true, Ind33: false, Ind34: st.Ind34,
	}})
}

// ---- screen calls: the list ----------------------------------------------------------

// Fmt01 is the key pressed on the list while FMT01 overlays it (FMT01 has no input
// fields): the same read as SFLCTL's, with C1POS unchanged.
func (s *Service) Fmt01(ctx context.Context, key Key, sealed string) (Outcome, error) {
	st, empty, err := s.open(sealed)
	if err != nil {
		return Outcome{}, err
	}
	if empty {
		return s.start(ctx, st)
	}
	if st.Screen != ScreenList {
		return Outcome{}, wrongScreen("FMT01", st.Screen)
	}
	return s.readList(ctx, st, key, nil)
}

// Sflctl is the key pressed on SFLCTL with the position field.
func (s *Service) Sflctl(ctx context.Context, key Key, c1pos, sealed string) (Outcome, error) {
	st, empty, err := s.open(sealed)
	if err != nil {
		return Outcome{}, err
	}
	if empty {
		return s.start(ctx, st)
	}
	if st.Screen != ScreenList {
		return Outcome{}, wrongScreen(ScreenList, st.Screen)
	}
	if utf8.RuneCountInString(c1pos) > domain.PosLen {
		return Outcome{}, invalid("Position to name must be at most %d characters", domain.PosLen)
	}
	return s.readList(ctx, st, key, map[string]string{"c1pos": c1pos})
}

func (s *Service) readList(ctx context.Context, st *State, key Key, sent map[string]string) (Outcome, error) {
	dev, in, err := st.Dev.Receive(s.formats["SFLCTL"], key.Name(), sent)
	if err != nil {
		return Outcome{}, s.refused(st, err)
	}
	st.Dev = dev
	return s.listKey(ctx, st, key, in["c1pos"])
}

// listKey is MAIN after EXFMT SFLCTL.
func (s *Service) listKey(ctx context.Context, st *State, key Key, c1pos string) (Outcome, error) {
	st.Msg = "" // MOVE *BLANKS MSGLIN
	st.C1pos = c1pos
	switch key {
	case KeyCF03, KeyCF12:
		return ended(), nil // GOTO ENDPGM, SETON LR
	case KeyRollUp: // *IN25
		if st.Ind34 {
			st.Msg = domain.MsgNoMore
		} else if err := s.lodpag(ctx, st); err != nil {
			return Outcome{}, err
		}
		return s.showList(st)
	case KeyCF06:
		return s.addprd(ctx, st)
	}
	same, err := s.samePos(st.C1pos, st.SvPos)
	if err != nil {
		return Outcome{}, err
	}
	if !same { // C1POS IFNE SVPOS
		if err := s.newpos(ctx, st); err != nil {
			return Outcome{}, err
		}
		return s.showList(st)
	}
	return s.prcopt(ctx, st)
}

// samePos compares two position fields as character fields: blank padded, in the
// collating sequence of the key column.
func (s *Service) samePos(a, b string) (bool, error) {
	if ccsid := s.repo.CCSID(); ccsid != 0 {
		c, err := db2access.CompareText(ccsid, a, b)
		if err != nil {
			return false, domainerr.Wrap(domainerr.InvalidArgument, "Position to name has a character the job CCSID cannot represent", err)
		}
		return c == 0, nil
	}
	ca, err1 := rpgops.NewChar(domain.PosLen, a)
	cb, err2 := rpgops.NewChar(domain.PosLen, b)
	if err := errors.Join(err1, err2); err != nil {
		return false, domainerr.Wrap(domainerr.InvalidArgument, "Position to name must be single-byte characters", err)
	}
	return ca.Equal(cb), nil
}

// ---- subfile page and rows -----------------------------------------------------------

// PageRow is one SFLREC row as written.
type PageRow struct {
	Prd  int64
	Name string
	Pric string
	Stck int64
	Disc string
}

// SflrecIn is a request of the subfile rpc.
type SflrecIn struct {
	Rows      []RowIn
	PageToken string
	State     string
	Key       Key
}

// RowIn is a row the user changed: its product number (an output field echoed) and S1OPT.
type RowIn struct {
	Prd int64
	Opt string
}

// SflrecOut is the answer of the subfile rpc.
type SflrecOut struct {
	Outcome       Outcome
	Rows          []PageRow
	Message       string
	NextPageToken string
	EndOfList     bool
}

func (s *Service) loadPage(ctx context.Context, tok pageToken) ([]PageRow, []domain.ListRow, bool, error) {
	rows, err := s.repo.Page(ctx, tok.PosKey, tok.Start, domain.PageSize)
	if err != nil {
		return nil, nil, false, err
	}
	out := make([]PageRow, len(rows))
	for i, r := range rows {
		out[i] = PageRow{Prd: r.Prd, Name: cut(strings.TrimRight(r.Name, " "), domain.ListNameLen),
			Pric: r.Pric.Plain(), Stck: r.Stck, Disc: strings.TrimRight(r.Disc, " ")}
	}
	return out, rows, len(rows) < domain.PageSize, nil
}

// writtenRow is a subfile row as the program wrote it, by lower-case field name.
func writtenRow(r PageRow) map[string]string {
	return map[string]string{"s1opt": "", "s1prd": strconv.FormatInt(r.Prd, 10), "s1name": r.Name,
		"s1pric": r.Pric, "s1stck": strconv.FormatInt(r.Stck, 10), "s1disc": r.Disc}
}

// Sflrec shows a page of the subfile, or acts on the rows the user changed on it.
func (s *Service) Sflrec(ctx context.Context, in SflrecIn) (SflrecOut, error) {
	st, empty, err := s.open(in.State)
	if err != nil {
		return SflrecOut{}, err
	}
	var started *Outcome
	if empty {
		o, err := s.start(ctx, st)
		if err != nil {
			return SflrecOut{}, err
		}
		started = &o
		in.PageToken = o.List.PageToken
	} else if st.Screen != ScreenList {
		return SflrecOut{}, wrongScreen("SFLREC", st.Screen)
	}
	tok := pageToken{PosKey: st.PosKey, Start: st.PageStart}
	if in.PageToken != "" {
		t, err := screenstate.Open[pageToken](s.seal, in.PageToken)
		if err != nil {
			return SflrecOut{}, domainerr.Wrap(domainerr.InvalidArgument, "page_token is not a token this service sealed, or was changed", err)
		}
		tok = t
	}
	if tok.Start < 0 || tok.Start > maxPageStart {
		return SflrecOut{}, invalid("page_token position is out of range")
	}
	for _, r := range in.Rows {
		if utf8.RuneCountInString(r.Opt) > 1 {
			return SflrecOut{}, invalid("Option must be 1 character")
		}
	}
	rows, _, end, err := s.loadPage(ctx, tok)
	if err != nil {
		return SflrecOut{}, err
	}
	out := SflrecOut{Rows: rows, EndOfList: end}
	if len(rows) == 0 {
		out.Message = domain.MsgNoProducts // LODPAG MOVEL MSG(6)
	}
	if !end {
		if out.NextPageToken, err = screenstate.Seal(s.seal, pageToken{PosKey: tok.PosKey, Start: tok.Start + len(rows)}); err != nil {
			return SflrecOut{}, domainerr.Wrap(domainerr.Internal, "seal page token", err)
		}
	}
	if len(in.Rows) == 0 && in.Key == KeyEnter { // a page request: nothing the program reads
		if started != nil {
			out.Outcome = *started
		} else {
			out.Outcome = Outcome{Next: ScreenList, State: in.State}
		}
		return out, nil
	}

	// The rows the user changed, as the display station hands them to the READC loop.
	byPrd := make(map[int64]PageRow, len(rows))
	for _, r := range rows {
		byPrd[r.Prd] = r
	}
	written := make([]map[string]string, len(in.Rows))
	sent := make([]map[string]string, len(in.Rows))
	for i, r := range in.Rows {
		if !inRange(r.Prd, domain.MaxPrd5) {
			return SflrecOut{}, invalid("Prod# must be -99999 to 99999")
		}
		pr, ok := byPrd[r.Prd]
		if !ok { // the record left the page (changed or deleted since): the row is still the user's
			pr = PageRow{Prd: r.Prd}
		}
		written[i] = writtenRow(pr)
		sent[i] = map[string]string{"s1opt": r.Opt}
	}
	dev, err := st.Dev.ReceiveRows(s.formats["SFLREC"], in.Key.Name(), written, sent)
	if err != nil {
		return SflrecOut{}, s.refused(st, err)
	}
	st.Dev = dev
	dev, c1, err := st.Dev.Receive(s.formats["SFLCTL"], in.Key.Name(), nil)
	if err != nil {
		return SflrecOut{}, s.refused(st, err)
	}
	st.Dev = dev
	o, err := s.listKey(ctx, st, in.Key, c1["c1pos"])
	if err != nil {
		return SflrecOut{}, err
	}
	out = SflrecOut{Outcome: o}
	if o.Next == ScreenList { // the page of the list the program shows next
		t, err := screenstate.Open[pageToken](s.seal, o.List.PageToken)
		if err != nil {
			return SflrecOut{}, domainerr.Wrap(domainerr.Internal, "page token", err)
		}
		if out.Rows, _, out.EndOfList, err = s.loadPage(ctx, t); err != nil {
			return SflrecOut{}, err
		}
		out.Message = o.List.Message
		if !out.EndOfList {
			if out.NextPageToken, err = screenstate.Seal(s.seal, pageToken{PosKey: t.PosKey, Start: t.Start + len(out.Rows)}); err != nil {
				return SflrecOut{}, domainerr.Wrap(domainerr.Internal, "seal page token", err)
			}
		}
	}
	return out, nil
}

// maxPageStart bounds a page token's position: PMPRD# is 5 digits, so a name list has at most 100000 records.
const maxPageStart = 100000

// cut is MOVEL into a field of n positions: the part that fits (by characters).
func cut(v string, n int) string {
	if utf8.RuneCountInString(v) <= n {
		return v
	}
	return string([]rune(v)[:n])
}

// ---- PRCOPT ---------------------------------------------------------------------------

// prcopt is PRCOPT: the READC loop over the rows the display station holds as changed.
func (s *Service) prcopt(ctx context.Context, st *State) (Outcome, error) {
	dev, rows := st.Dev.ChangedRows("SFLREC")
	st.Dev = dev
	st.Queue = nil
	for _, r := range rows {
		prd, err := strconv.ParseInt(r["s1prd"], 10, 64)
		if err != nil {
			return Outcome{}, domainerr.Wrap(domainerr.Internal, "subfile row", err)
		}
		st.Queue = append(st.Queue, QItem{Prd: prd, Opt: r["s1opt"]})
	}
	return s.runQueue(ctx, st)
}

// runQueue continues the READC loop; when it ends, EXSR NEWPOS and MAIN show the list.
func (s *Service) runQueue(ctx context.Context, st *State) (Outcome, error) {
	for len(st.Queue) > 0 {
		it := st.Queue[0]
		st.Queue = st.Queue[1:]
		var o *Outcome
		var err error
		switch it.Opt { // S1OPT CASEQ
		case "2":
			o, err = s.chgprd(ctx, st, it.Prd)
		case "4":
			o, err = s.dltprd(ctx, st, it.Prd)
		case "5":
			o, err = s.dspprd(ctx, st, it.Prd)
		}
		if err != nil {
			return Outcome{}, err
		}
		if o != nil {
			return *o, nil
		}
	}
	if err := s.newpos(ctx, st); err != nil {
		return Outcome{}, err
	}
	return s.showList(st)
}

// ---- the detail screen --------------------------------------------------------------

// d1 holds the fields of DTLREC.
type d1 struct {
	Prd        int64
	Name       string
	Sup, Catg  int64
	Qpu        string
	Pric       string
	Stck, Onor int64
	Rolv       int64
	Disc       string
	Supn, Catn string
	Msg        string
}

func (d d1) values(mode string) map[string]string {
	i := func(v int64) string { return strconv.FormatInt(v, 10) }
	return map[string]string{"d1mode": mode, "d1prd": i(d.Prd), "d1name": d.Name, "d1sup": i(d.Sup), "d1catg": i(d.Catg),
		"d1qpu": d.Qpu, "d1pric": d.Pric, "d1stck": i(d.Stck), "d1onor": i(d.Onor), "d1rolv": i(d.Rolv),
		"d1disc": d.Disc, "d1supn": d.Supn, "d1catn": d.Catn, "d1msg": d.Msg}
}

func d1Of(in map[string]string) (d1, error) {
	var d d1
	var errs [6]error
	d.Prd, errs[0] = strconv.ParseInt(in["d1prd"], 10, 64)
	d.Sup, errs[1] = strconv.ParseInt(in["d1sup"], 10, 64)
	d.Catg, errs[2] = strconv.ParseInt(in["d1catg"], 10, 64)
	d.Stck, errs[3] = strconv.ParseInt(in["d1stck"], 10, 64)
	d.Onor, errs[4] = strconv.ParseInt(in["d1onor"], 10, 64)
	d.Rolv, errs[5] = strconv.ParseInt(in["d1rolv"], 10, 64)
	if err := errors.Join(errs[:]...); err != nil {
		return d1{}, domainerr.Wrap(domainerr.Internal, "screen field", err)
	}
	d.Name, d.Qpu, d.Pric, d.Disc = in["d1name"], in["d1qpu"], in["d1pric"], in["d1disc"]
	d.Supn, d.Catn, d.Msg = in["d1supn"], in["d1catn"], in["d1msg"]
	return d, nil
}

func (s *Service) product(d d1, prd int64) (domain.Product, error) {
	pric, _, err := s.pricPic.ParseDec(d.Pric, cobolnum.Prohibited)
	if err != nil {
		return domain.Product{}, domainerr.Wrap(domainerr.InvalidArgument, "Unit price must be a number of at most 7 whole and 2 decimal digits", err)
	}
	return domain.Product{Prd: prd, Name: d.Name, Sup: d.Sup, Catg: d.Catg, Qpu: d.Qpu, Pric: pric,
		Stck: d.Stck, Onor: d.Onor, Rolv: d.Rolv, Disc: d.Disc}, nil
}

func imageOf(p domain.Product) *Image {
	return &Image{Prd: p.Prd, Name: p.Name, Sup: p.Sup, Catg: p.Catg, Qpu: p.Qpu, Pric: p.Pric.Plain(),
		Stck: p.Stck, Onor: p.Onor, Rolv: p.Rolv, Disc: p.Disc}
}

func (s *Service) fromImage(i *Image) (domain.Product, error) {
	if i == nil {
		return domain.Product{}, domainerr.New(domainerr.FailedPrecondition, "The program holds no record for this screen")
	}
	pric, _, err := s.pricPic.ParseDec(i.Pric, cobolnum.Prohibited)
	if err != nil {
		return domain.Product{}, domainerr.Wrap(domainerr.Internal, "record image", err)
	}
	return domain.Product{Prd: i.Prd, Name: i.Name, Sup: i.Sup, Catg: i.Catg, Qpu: i.Qpu, Pric: pric,
		Stck: i.Stck, Onor: i.Onor, Rolv: i.Rolv, Disc: i.Disc}, nil
}

// movscr is MOVSCR: the record into the screen fields, then GETNAM.
func (s *Service) movscr(ctx context.Context, p domain.Product) (d1, bool, bool, error) {
	d := d1{Prd: p.Prd, Name: strings.TrimRight(p.Name, " "), Sup: p.Sup, Catg: p.Catg, Qpu: strings.TrimRight(p.Qpu, " "),
		Pric: p.Pric.Plain(), Stck: p.Stck, Onor: p.Onor, Rolv: p.Rolv, Disc: strings.TrimRight(p.Disc, " ")}
	supMissing, catMissing, err := s.getnam(ctx, &d)
	return d, supMissing, catMissing, err
}

// getnam is GETNAM: the supplier and category names; the results are *IN93 and *IN94.
func (s *Service) getnam(ctx context.Context, d *d1) (supMissing, catMissing bool, err error) {
	d.Supn, d.Catn = "", ""
	name, found, err := s.repo.SupplierName(ctx, d.Sup)
	if err != nil {
		return false, false, err
	}
	supMissing = !found
	if found {
		d.Supn = cut(strings.TrimRight(name, " "), domain.NameLen)
	}
	code, err := domain.CategoryCode(d.Catg)
	if err != nil {
		return false, false, err
	}
	desc, found, err := s.repo.CategoryDesc(ctx, code)
	if err != nil {
		return false, false, err
	}
	catMissing = !found
	if found {
		d.Catn = cut(strings.TrimRight(desc, " "), domain.NameLen)
	}
	return supMissing, catMissing, nil
}

// showDetail writes DTLREC (EXFMT) with the indicators of the mode and of the edit.
func (s *Service) showDetail(st *State, d d1, ed domain.EditResult, message string) (Outcome, error) {
	st.Dev = st.Dev.Wrote("DTLREC", d.values(st.Mode))
	st.Screen = ScreenDetail
	return s.finish(st, Outcome{Next: ScreenDetail, Detail: &DetailScreen{
		Mode: st.Mode, Prd: d.Prd, Name: d.Name, Sup: d.Sup, Catg: d.Catg, Qpu: d.Qpu, Pric: d.Pric,
		Stck: d.Stck, Onor: d.Onor, Rolv: d.Rolv, Disc: d.Disc, Supn: d.Supn, Catn: d.Catn, Msg: d.Msg,
		Message: message, Ind40: true, Ind41: st.Mode == domain.ModeDisplay,
		Ind51: ed.Indicator(51), Ind52: ed.Indicator(52), Ind53: ed.Indicator(53), Ind54: ed.Indicator(54), Ind55: ed.Indicator(55),
	}})
}

// chgprd is CHGPRD up to its EXFMT.
func (s *Service) chgprd(ctx context.Context, st *State, prd int64) (*Outcome, error) {
	p, found, err := s.repo.Get(ctx, prd)
	if err != nil {
		return nil, err
	}
	if !found {
		st.Msg = domain.MsgNotFound
		return nil, nil
	}
	return s.openDetail(ctx, st, domain.ModeChange, p)
}

// dspprd is DSPPRD up to its EXFMT: a record that is not found shows nothing.
func (s *Service) dspprd(ctx context.Context, st *State, prd int64) (*Outcome, error) {
	p, found, err := s.repo.Get(ctx, prd)
	if err != nil || !found {
		return nil, err
	}
	return s.openDetail(ctx, st, domain.ModeDisplay, p)
}

func (s *Service) openDetail(ctx context.Context, st *State, mode string, p domain.Product) (*Outcome, error) {
	d, _, _, err := s.movscr(ctx, p)
	if err != nil {
		return nil, err
	}
	st.Mode, st.Orig = mode, imageOf(p)
	o, err := s.showDetail(st, d, domain.EditResult{}, "")
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// addprd is ADDPRD up to its EXFMT: CLRSCR, then IN NXTPRD.
func (s *Service) addprd(ctx context.Context, st *State) (Outcome, error) {
	n, err := s.counter.Peek(ctx)
	if err != nil {
		return Outcome{}, err
	}
	st.Mode, st.Orig = domain.ModeAdd, nil
	d := d1{Prd: n, Disc: "N"}
	return s.showDetail(st, d, domain.EditResult{}, "")
}

// DetailIn is a request of the DTLREC rpc.
type DetailIn struct {
	Key              Key
	Name             string
	Sup, Catg        int64
	Qpu, Pric        string
	Stck, Onor, Rolv int64
	Disc             string
	State            string
}

func inRange(v int64, max int64) bool { return v >= -max && v <= max }

func (in DetailIn) validate(pic cobolnum.Pic) error {
	switch {
	case utf8.RuneCountInString(in.Name) > domain.NameLen:
		return invalid("Product name must be at most %d characters", domain.NameLen)
	case utf8.RuneCountInString(in.Qpu) > domain.QpuLen:
		return invalid("Qty per unit must be at most %d characters", domain.QpuLen)
	case utf8.RuneCountInString(in.Disc) > 1:
		return invalid("Discontinued must be 1 character (Y or N)")
	case !inRange(in.Sup, domain.MaxPrd5):
		return invalid("Supplier must be -99999 to 99999")
	case !inRange(in.Catg, domain.MaxCat3):
		return invalid("Category must be -999 to 999")
	case !inRange(in.Stck, domain.MaxPrd5):
		return invalid("Units in stock must be -99999 to 99999")
	case !inRange(in.Onor, domain.MaxPrd5):
		return invalid("Units on order must be -99999 to 99999")
	case !inRange(in.Rolv, domain.MaxPrd5):
		return invalid("Reorder level must be -99999 to 99999")
	}
	if in.Pric != "" {
		if !decimalText(in.Pric, 7, 2) {
			return invalid("Unit price must be -9999999.99 to 9999999.99 with at most 2 decimals")
		}
		if _, _, err := pic.ParseDec(in.Pric, cobolnum.Prohibited); err != nil {
			return invalid("Unit price must be -9999999.99 to 9999999.99 with at most 2 decimals")
		}
	}
	return nil
}

// decimalText checks plain decimal text: optional sign, at most whole integer digits and
// dec decimals.
func decimalText(v string, whole, dec int) bool {
	t := strings.TrimPrefix(strings.TrimPrefix(v, "+"), "-")
	ip, fp, _ := strings.Cut(t, ".")
	if ip == "" && fp == "" || len(ip) > whole || len(fp) > dec {
		return false
	}
	for _, r := range ip + fp {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Dtlrec is the key pressed on DTLREC.
func (s *Service) Dtlrec(ctx context.Context, in DetailIn) (Outcome, error) {
	st, empty, err := s.open(in.State)
	if err != nil {
		return Outcome{}, err
	}
	if empty {
		return s.start(ctx, st)
	}
	if st.Screen != ScreenDetail {
		return Outcome{}, wrongScreen(ScreenDetail, st.Screen)
	}
	if in.Key == KeyRollUp || in.Key == KeyCF06 {
		return Outcome{}, invalid("Key %s is not defined on format DTLREC (Enter, F3 and F12 are)", in.Key.Name())
	}
	if err := in.validate(s.pricPic); err != nil {
		return Outcome{}, err
	}
	if in.Pric == "" {
		in.Pric = "0"
	}
	// PR fields keep the value the screen was shown with: D1PRD always, all others in DISPLAY mode.
	sent := map[string]string{}
	if st.Mode != domain.ModeDisplay {
		i := func(v int64) string { return strconv.FormatInt(v, 10) }
		sent = map[string]string{"d1name": in.Name, "d1sup": i(in.Sup), "d1catg": i(in.Catg), "d1qpu": in.Qpu,
			"d1pric": in.Pric, "d1stck": i(in.Stck), "d1onor": i(in.Onor), "d1rolv": i(in.Rolv), "d1disc": in.Disc}
	}
	dev, got, err := st.Dev.Receive(s.formats["DTLREC"], in.Key.Name(), sent)
	if err != nil {
		return Outcome{}, s.refused(st, err)
	}
	st.Dev = dev
	d, err := d1Of(got)
	if err != nil {
		return Outcome{}, err
	}
	d.Msg = "" // MOVE *BLANKS D1MSG
	switch st.Mode {
	case domain.ModeDisplay: // EXFMT DTLREC, then ENDIF: no key is tested
		return s.runQueue(ctx, st)
	case domain.ModeChange:
		if in.Key == KeyCF12 || in.Key == KeyCF03 {
			return s.runQueue(ctx, st) // GOTO CHGX
		}
	case domain.ModeAdd:
		if in.Key == KeyCF12 || in.Key == KeyCF03 { // ADDCAN: UNLOCK NXTPRD makes no data area call
			if err := s.newpos(ctx, st); err != nil {
				return Outcome{}, err
			}
			return s.showList(st)
		}
	default:
		return Outcome{}, wrongScreen(ScreenDetail, st.Screen)
	}

	// EDTPRD
	p, err := s.product(d, d.Prd)
	if err != nil {
		return Outcome{}, err
	}
	supMissing, catMissing, err := s.getnam(ctx, &d)
	if err != nil {
		return Outcome{}, err
	}
	d.Pric = p.Pric.Plain()
	ed := domain.Edit(p, supMissing, catMissing)
	if ed.Error { // *IN50: CAB back to CHG1 / ADD1
		d.Msg = ed.Msg
		return s.showDetail(st, d, ed, d.Msg)
	}
	if st.Mode == domain.ModeAdd {
		return s.finishAdd(ctx, st, p)
	}
	return s.finishChange(ctx, st, d, p)
}

// finishChange is MOVFIL, UPDATE PRDMSTR and MSG(2): written only if the record is still
// the image the screen showed.
func (s *Service) finishChange(ctx context.Context, st *State, d d1, p domain.Product) (Outcome, error) {
	shown, err := s.fromImage(st.Orig)
	if err != nil {
		return Outcome{}, err
	}
	p.Prd = shown.Prd // MOVFIL does not touch PMPRD#
	changed, err := s.repo.Update(ctx, shown, p)
	if err != nil {
		return Outcome{}, err
	}
	if changed {
		st.Msg = domain.MsgChanged
		return s.runQueue(ctx, st)
	}
	// PORT-NOTE: [A concurrent change shows the current record with the conflict message] on the 5250 the
	// record stays locked for the whole screen, so a second job waits; a stateless port holds no lock and
	// writes only when the record still equals the image shown (declared deviation, not measured on IBM i).
	cur, found, err := s.repo.Get(ctx, shown.Prd)
	if err != nil {
		return Outcome{}, err
	}
	if !found {
		st.Msg = domain.MsgNotFound
		return s.runQueue(ctx, st)
	}
	nd, _, _, err := s.movscr(ctx, cur)
	if err != nil {
		return Outcome{}, err
	}
	st.Orig = imageOf(cur)
	nd.Msg = cut(screenstate.ConflictMessage, 78)
	o, err := s.showDetail(st, nd, domain.EditResult{}, screenstate.ConflictMessage)
	return o, err
}

// finishAdd is MOVFIL, WRITE PRDMSTR, then ADD 1 and OUT NXTPRD, MSG(3) and NEWPOS.
func (s *Service) finishAdd(ctx context.Context, st *State, p domain.Product) (Outcome, error) {
	if err := s.repo.Insert(ctx, p); err != nil {
		return Outcome{}, err
	}
	if _, err := s.counter.Next(ctx); err != nil {
		return Outcome{}, err
	}
	st.Msg = domain.MsgAdded
	if err := s.newpos(ctx, st); err != nil { // 06 EXSR NEWPOS
		return Outcome{}, err
	}
	return s.showList(st)
}

// ---- the delete screen ---------------------------------------------------------------

// dltprd is DLTPRD up to its EXFMT.
func (s *Service) dltprd(ctx context.Context, st *State, prd int64) (*Outcome, error) {
	p, found, err := s.repo.Get(ctx, prd)
	if err != nil {
		return nil, err
	}
	if !found {
		st.Msg = domain.MsgNotFound
		return nil, nil
	}
	st.Orig = imageOf(p)
	o, err := s.showDelete(st, p, "")
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func (s *Service) showDelete(st *State, p domain.Product, message string) (Outcome, error) {
	name := strings.TrimRight(p.Name, " ")
	st.Dev = st.Dev.Wrote("DLTREC", map[string]string{"d2prd": strconv.FormatInt(p.Prd, 10), "d2name": name, "d2conf": "N"})
	st.Screen = ScreenDelete
	return s.finish(st, Outcome{Next: ScreenDelete, Delete: &DeleteScreen{Prd: p.Prd, Name: name, Conf: "N", Message: message}})
}

// Dltrec is the key pressed on DLTREC.
func (s *Service) Dltrec(ctx context.Context, key Key, conf, sealed string) (Outcome, error) {
	st, empty, err := s.open(sealed)
	if err != nil {
		return Outcome{}, err
	}
	if empty {
		return s.start(ctx, st)
	}
	if st.Screen != ScreenDelete {
		return Outcome{}, wrongScreen(ScreenDelete, st.Screen)
	}
	if key == KeyRollUp || key == KeyCF06 {
		return Outcome{}, invalid("Key %s is not defined on format DLTREC (Enter and F12 are)", key.Name())
	}
	if utf8.RuneCountInString(conf) > 1 {
		return Outcome{}, invalid("Are you sure must be 1 character (Y or N)")
	}
	dev, got, err := st.Dev.Receive(s.formats["DLTREC"], key.Name(), map[string]string{"d2conf": conf})
	if err != nil {
		return Outcome{}, s.refused(st, err)
	}
	st.Dev = dev
	if key == KeyCF12 { // GOTO DLTX
		return s.runQueue(ctx, st)
	}
	if got["d2conf"] != "Y" { // D2CONF IFEQ 'Y'
		return s.runQueue(ctx, st)
	}
	shown, err := s.fromImage(st.Orig)
	if err != nil {
		return Outcome{}, err
	}
	deleted, err := s.repo.Delete(ctx, shown)
	if err != nil {
		return Outcome{}, err
	}
	if deleted {
		st.Msg = domain.MsgDeleted
		return s.runQueue(ctx, st)
	}
	// PORT-NOTE: [A concurrent change shows the current record with the conflict message] same optimistic rule as the change.
	cur, found, err := s.repo.Get(ctx, shown.Prd)
	if err != nil {
		return Outcome{}, err
	}
	if !found {
		st.Msg = domain.MsgNotFound
		return s.runQueue(ctx, st)
	}
	st.Orig = imageOf(cur)
	return s.showDelete(st, cur, screenstate.ConflictMessage)
}
