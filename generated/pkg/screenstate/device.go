package screenstate

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// What the display station does with a record format before the program sees a key
// (ADR-0072 amendments 16 and 17), measured on PUB400
// (docs/evidence/pub400-nwc600-probe-session-2026-12-25/):
//
//   - It upper-cases what is typed into an input field without CHECK(LC), at the
//     keystroke, so the host never receives lower case there.
//   - On Enter or a CF key it refuses a changed field whose value is outside VALUES,
//     before the program runs.
//   - The input it sent last for a format stays in the file's input buffer, even when
//     that read was refused. A CA key returns no field data, so the program's READ gets
//     that buffer: the input of the latest read since the last write of the format, or,
//     with none, the values last written. Neither the fields sent with the CA key nor
//     simply the written values reproduce the host.
//   - The rows of a subfile read stay changed even when that read was refused, so a READC
//     after a CA key, with no reload in between, returns them (ADR-0072 amendment 19,
//     docs/evidence/pub400-nwc500-subfile-ca-probe-2026-12-25/).
//   - A CF key returns the rows like Enter: VALUES refuses it, and the rows it sends
//     reach the next READC (ADR-0072 amendment 20,
//     docs/evidence/pub400-subfile-ca-twins-2026-12-25/).
//
// Device keeps those per-format buffers. The service stores it in its own sealed state
// (a field of the State struct it passes to Seal) and runs every key of every format
// through Receive, every subfile read through ReceiveRows, every READC loop through
// ChangedRows, and every output operation through Wrote.

// InvalidValueMessage is the display station's message for a value outside VALUES.
const InvalidValueMessage = "Value entered for field is not valid."

// Field is what the display station knows of one input-capable field.
type Field struct {
	Name   string   // the field name (matched without regard to case)
	LC     bool     // CHECK(LC): the case is kept; otherwise input is upper-cased
	Values []string // VALUES: the only values accepted on Enter or a CF key; empty for any
}

// Format is one record format's input-capable fields.
type Format struct {
	Name   string
	Fields []Field
}

// Device is the display station's state for one display file. Keys are upper-case
// format names, then lower-case field names (the contract's proto field names).
type Device struct {
	Written map[string]map[string]string `json:"written,omitempty"` // values of the last write of each format
	Read    map[string]map[string]string `json:"read,omitempty"`    // input of the latest read since that write
	// Rows are each subfile record format's changed rows of its latest read since its
	// last write or clear, not yet read by the program's READC (ReceiveRows, ChangedRows).
	Rows map[string][]map[string]string `json:"rows,omitempty"`
}

// Refusal is a read the display station refused (VALUES). The program did not run.
// Device is the state to seal into the refusal's screen_state: it records the refused
// input as the format's latest read, which a later CA key on the format returns.
type Refusal struct {
	Format, Field, Value string
	Device               Device
}

func (r *Refusal) Error() string { return InvalidValueMessage }

// IsCAKey reports whether key (`CA10`, or the enum value `NWC600_KEY_CA10`) is a
// command attention key, which returns no input field data.
func IsCAKey(key string) bool {
	k := strings.ToUpper(key)
	if i := strings.LastIndex(k, "KEY_"); i >= 0 {
		k = k[i+len("KEY_"):]
	}
	d, ok := strings.CutPrefix(k, "CA")
	return ok && d != "" && strings.Trim(d, "0123456789") == ""
}

// Wrote records an output operation of format with values (the fields as written,
// by field name): the new screen, which a CA key returns while no input is read. On a
// subfile record format it is a write of the subfile: call Wrote(sflFormat, nil) at a
// SFLCLR or reload, which drops the subfile's changed rows (ReceiveRows).
// The sealed state is readable by the client, so values never holds what the screen
// does not show (a DSPATR(ND) field is written blank). It returns a new Device; d is
// not changed.
func (d Device) Wrote(format string, values map[string]string) Device {
	out := d.clone()
	fk := strings.ToUpper(format)
	out.Written[fk] = lowerKeys(values)
	delete(out.Read, fk)
	out.dropRows(fk) // a write or clear (SFLCLR, reload) of a subfile drops its changed rows
	return out
}

// Receive is the display station handing the program one key on format f, with the
// fields the request sent. It returns the new Device and the input the program's READ
// gets (lower-case field names): the format's written values with its input-capable
// fields as the device returns them. Only f's input-capable fields are taken from
// sent, looked up by lower-case name (the contract's proto field name), else by the
// DDS name as written; anything else
// in sent (hidden or output fields, USING inputs) is not screen input and is ignored.
//
//   - CA key: sent is ignored; the input is the latest read since the last write of
//     the format, else the values last written. Nothing is refused.
//   - Any other key of the key enum (Enter, CFnn, ROLLUP, ROLLDOWN, PAGEUP, PAGEDOWN),
//     all of which return data: fields without LC are upper-cased, the result is the
//     format's latest read, and a changed field outside its VALUES is a *Refusal
//     carrying the Device to seal. A field is changed when it differs from the value
//     last written (blank for a field never written), the closest the API gets to
//     the MDT.
//
// On a refusal the program does not run: answer it with screengrpc.Refused. A format
// with no name (not in the descriptor) is an error, never a silent pass.
func (d Device) Receive(f Format, key string, sent map[string]string) (Device, map[string]string, error) {
	if f.Name == "" {
		return d.clone(), nil, errors.New("screenstate: Receive of a format that is not in the descriptor")
	}
	fk := strings.ToUpper(f.Name)
	if IsCAKey(key) {
		in, ok := d.Read[fk]
		if !ok {
			in = d.Written[fk]
		}
		return d.clone(), orEmpty(copyStrings(in)), nil
	}
	in, field := take(f, d.Written[fk], sent)
	out := d.clone()
	out.Read[fk] = in
	if field != "" {
		return out, nil, &Refusal{Format: fk, Field: field, Value: in[field], Device: out}
	}
	return out, copyStrings(in), nil
}

// ReceiveRows is the display station handing the program the subfile rows of one read
// of the subfile record format f with key (the subfile rpc's `rows` and `key`; the
// enum's unset value is Enter). sent[i] is the i-th row of the request, written[i] that
// row as the program last wrote it (the page row the service reads again for the page
// token); the two have the same length.
//
//   - CA key: no field data reaches the program, so sent is ignored and the Device is
//     unchanged: the rows of an earlier read stay pending (ADR-0072 amendment 19).
//   - Enter or any other key (CFnn, ROLLUP, ...), all of which return data: each row
//     gets Receive's rule for such a key: only f's input-capable fields are taken from
//     sent, fields without LC are upper-cased, and a changed field outside its VALUES is
//     a *Refusal (the first in row order, then in descriptor order) carrying the Device
//     to seal. A CF key is Enter here: measured on PUB400 on NW500R, NW510R and NW520R
//     (CF06, CF12), F6 and F12 with X on a row are refused with the VALUES message and
//     the program does not run, and F6 with 4 typed on a row and no Enter delivers that
//     row to the READC after the add screen, which deletes it (ADR-0072 amendment 20,
//     docs/evidence/pub400-subfile-ca-twins-2026-12-25/).
//
// The rows of a read that differ from their written values, in request order (the
// contract's rows carry no relative record number, so a row is identified by its
// position in the request), become the subfile's changed rows, refused or not,
// replacing those of any earlier read. The program's READC gets them from ChangedRows.
// They stay pending across a CA key and other formats' writes, until ChangedRows reads
// them or Wrote of f (a subfile write, SFLCLR or reload) drops them. Measured on PUB400
// (docs/evidence/pub400-nwc500-subfile-ca-probe-2026-12-25/, ADR-0072 amendment 19): on
// NWC500 a refused Enter with 4 on one row, then F6 and F12 (CA keys), deletes that row.
// That a refused row is returned too (the X row of the probe) is a hypothesis consistent
// with data management keeping all row input; the program ignores it, so it is not observed.
func (d Device) ReceiveRows(f Format, key string, written, sent []map[string]string) (Device, error) {
	if f.Name == "" {
		return d.clone(), errors.New("screenstate: ReceiveRows of a format that is not in the descriptor")
	}
	if IsCAKey(key) {
		return d.clone(), nil
	}
	if len(written) != len(sent) {
		return d.clone(), fmt.Errorf("screenstate: ReceiveRows of %d sent rows with %d written rows", len(sent), len(written))
	}
	fk := strings.ToUpper(f.Name)
	var changed []map[string]string
	refusal := &Refusal{Format: fk}
	for i := range sent {
		in, field := take(f, written[i], sent[i])
		if field != "" && refusal.Field == "" {
			refusal.Field, refusal.Value = field, in[field]
		}
		if rowChanged(f, written[i], in) {
			changed = append(changed, in)
		}
	}
	out := d.clone()
	out.dropRows(fk)
	if len(changed) > 0 {
		if out.Rows == nil {
			out.Rows = map[string][]map[string]string{}
		}
		out.Rows[fk] = changed
	}
	if refusal.Field != "" {
		refusal.Device = out.clone() // not shared with the returned Device
		return out, refusal
	}
	return out, nil
}

// ChangedRows is the program's READC loop on the subfile record format: the changed rows
// the display station holds for it (ReceiveRows), in request order, and the new Device,
// which no longer holds them. With none it returns no rows. After a CA key this is the
// refused read's rows, as on the host.
func (d Device) ChangedRows(format string) (Device, []map[string]string) {
	fk := strings.ToUpper(format)
	out := d.clone()
	rows := out.Rows[fk]
	out.dropRows(fk)
	return out, rows
}

// dropRows removes format fk's changed rows, leaving Rows nil when none are left, so a
// Device decoded from its own JSON is equal to it.
func (d *Device) dropRows(fk string) {
	delete(d.Rows, fk)
	if len(d.Rows) == 0 {
		d.Rows = nil
	}
}

// rowChanged reports whether an input-capable field of row in differs from written.
func rowChanged(f Format, written, in map[string]string) bool {
	for _, fl := range f.Fields {
		k := strings.ToLower(fl.Name)
		if !unchanged(fl, written[k], in[k]) {
			return true
		}
	}
	return false
}

// take is the display station's read of f for a key that returns data: written with
// f's input-capable fields taken from sent (by lower-case name, else the DDS name),
// upper-cased without LC. field names the first changed field, in descriptor order,
// whose value is outside its VALUES; "" when none is.
func take(f Format, written, sent map[string]string) (in map[string]string, field string) {
	in = orEmpty(copyStrings(written))
	for _, fl := range f.Fields {
		k := strings.ToLower(fl.Name)
		v, typed := sent[k]
		if !typed {
			v, typed = sent[fl.Name] // the DDS spelling, as a second choice
		}
		if !typed {
			continue
		}
		if !fl.LC {
			v = strings.ToUpper(v)
		}
		in[k] = v
	}
	for _, fl := range f.Fields {
		k := strings.ToLower(fl.Name)
		if len(fl.Values) == 0 || unchanged(fl, written[k], in[k]) {
			continue
		}
		if !allowed(fl.Values, in[k]) {
			return in, k
		}
	}
	return in, ""
}

// unchanged compares a field with the value last written as the device holds them:
// upper-cased without LC, trailing blanks ignored.
func unchanged(fl Field, was, v string) bool {
	if !fl.LC {
		was = strings.ToUpper(was)
	}
	return strings.TrimRight(was, " ") == strings.TrimRight(v, " ")
}

func orEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// FormatsFromDescriptor reads the platform screen descriptor the service embeds
// (DescribeScreen's JSON) into the display station's facts of every format, by
// upper-case format name: input-capable fields (usage I or B), CHECK(LC) and VALUES.
func FormatsFromDescriptor(descriptor []byte) (map[string]Format, error) {
	var desc struct {
		Formats []struct {
			Name   string `json:"name"`
			Fields []struct {
				Name   string   `json:"name"`
				Usage  string   `json:"usage"`
				Checks []string `json:"checks"`
				Values []string `json:"values"`
			} `json:"fields"`
		} `json:"formats"`
	}
	if err := json.Unmarshal(descriptor, &desc); err != nil {
		return nil, fmt.Errorf("screenstate: descriptor: %w", err)
	}
	if len(desc.Formats) == 0 {
		return nil, errors.New("screenstate: descriptor has no formats")
	}
	out := make(map[string]Format, len(desc.Formats))
	for _, df := range desc.Formats {
		f := Format{Name: strings.ToUpper(df.Name)}
		for _, fl := range df.Fields {
			if fl.Usage != "I" && fl.Usage != "B" {
				continue
			}
			lc := false
			for _, c := range fl.Checks {
				lc = lc || strings.EqualFold(c, "LC")
			}
			f.Fields = append(f.Fields, Field{Name: fl.Name, LC: lc, Values: fl.Values})
		}
		out[f.Name] = f
	}
	return out, nil
}

// allowed compares as the display station does: a field's value is blank-padded to
// its length, so trailing blanks never matter.
func allowed(values []string, v string) bool {
	v = strings.TrimRight(v, " ")
	for _, a := range values {
		if strings.TrimRight(a, " ") == v {
			return true
		}
	}
	return false
}

func (d Device) clone() Device {
	out := Device{
		Written: make(map[string]map[string]string, len(d.Written)),
		Read:    make(map[string]map[string]string, len(d.Read)),
	}
	if len(d.Rows) > 0 {
		out.Rows = make(map[string][]map[string]string, len(d.Rows))
	}
	for k, v := range d.Written {
		out.Written[k] = copyStrings(v)
	}
	for k, v := range d.Read {
		out.Read[k] = copyStrings(v)
	}
	for k, rows := range d.Rows {
		c := make([]map[string]string, len(rows))
		for i, r := range rows {
			c[i] = copyStrings(r)
		}
		out.Rows[k] = c
	}
	return out
}

func copyStrings(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func lowerKeys(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[strings.ToLower(k)] = v
	}
	return out
}
