package application_test

import (
	"fmt"
	"testing"

	"milton_prism/core/services/nw400r/application"
	"milton_prism/core/shared/domainerr"
)

func TestFirstCallShowsFirstPageOfEmptyFile(t *testing.T) {
	e := newEnv(t)
	o := e.start()
	if o.Next != "SFLCTL" || o.List == nil || o.State == "" {
		t.Fatalf("%+v", o)
	}
	l := o.List
	if l.Ind31 || !l.Ind32 || l.Ind33 || !l.Ind34 || l.Message != "No products found" {
		t.Fatalf("list %+v", l)
	}
	p := e.page(o)
	if len(p.Rows) != 0 || !p.EndOfList || p.NextPageToken != "" {
		t.Fatalf("page %+v", p)
	}
}

func TestFirstPageAndRollUpOverFourteenProducts(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 14; i++ { // inserted out of name order
		n := (i*5)%14 + 1
		e.product(int64(n), fmt.Sprintf("Prod %02d", n), 0, 7, "1.00", 1)
	}
	o := e.start()
	if !o.List.Ind31 || !o.List.Ind32 || o.List.Ind34 || o.List.Message != "" {
		t.Fatalf("list %+v", o.List)
	}
	p := e.page(o)
	if len(p.Rows) != 12 || p.EndOfList || p.NextPageToken == "" {
		t.Fatalf("page %+v", p)
	}
	if p.Rows[0].Name != "Prod 01" || p.Rows[11].Name != "Prod 12" {
		t.Fatalf("names %q", names(p.Rows))
	}
	if p.Rows[0].Pric != "1.00" {
		t.Fatalf("price %q", p.Rows[0].Pric)
	}
	// the page the token names is readable on its own
	next, err := e.app.Sflrec(e.ctx, application.SflrecIn{PageToken: p.NextPageToken, State: o.State})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, names(next.Rows), []string{"Prod 13", "Prod 14"})
	if !next.EndOfList || next.NextPageToken != "" {
		t.Fatalf("%+v", next)
	}
	// ROLLUP loads the next page into the subfile
	r, err := e.app.Sflctl(e.ctx, application.KeyRollUp, "", o.State)
	if err != nil {
		t.Fatal(err)
	}
	if !r.List.Ind31 || !r.List.Ind34 || r.List.Message != "" {
		t.Fatalf("%+v", r.List)
	}
	pg := e.page(r)
	eq(t, names(pg.Rows), []string{"Prod 13", "Prod 14"})
	// ROLLUP at the end: the program's own message, the same page
	r2, err := e.app.Sflctl(e.ctx, application.KeyRollUp, "", r.State)
	if err != nil {
		t.Fatal(err)
	}
	if r2.List.Message != "No more records" || !r2.List.Ind34 || !r2.List.Ind31 {
		t.Fatalf("%+v", r2.List)
	}
	eq(t, names(e.page(r2).Rows), []string{"Prod 13", "Prod 14"})
}

func TestExactlyTwelveThenEmptyPage(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 12; i++ {
		e.product(int64(i), fmt.Sprintf("P%02d", i), 0, 7, "2.50", 1)
	}
	o := e.start()
	if o.List.Ind34 { // the 12 reads never hit end of file
		t.Fatal("SFLEND on with exactly 12 rows")
	}
	p := e.page(o)
	if len(p.Rows) != 12 || p.EndOfList || p.NextPageToken == "" {
		t.Fatalf("%+v", p)
	}
	r, err := e.app.Sflctl(e.ctx, application.KeyRollUp, "", o.State)
	if err != nil {
		t.Fatal(err)
	}
	if r.List.Ind31 || !r.List.Ind32 || !r.List.Ind34 || r.List.Message != "No products found" {
		t.Fatalf("%+v", r.List)
	}
}

func TestEBCDICOrderPositioningAndEqualNames(t *testing.T) {
	e := newEnv(t)
	e.product(1, "1ST", 0, 7, "1.00", 1)
	e.product(2, "ZZZ", 0, 7, "1.00", 1)
	e.product(3, "ABC", 0, 7, "1.00", 1)
	e.product(4, "abc", 0, 7, "1.00", 1)
	e.product(5, "ABC", 0, 7, "1.00", 1) // equal key: arrival order
	o := e.start()
	p := e.page(o)
	eq(t, names(p.Rows), []string{"abc", "ABC", "ABC", "ZZZ", "1ST"}) // lower case, upper case, digits
	if p.Rows[1].Prd != 3 || p.Rows[2].Prd != 5 {
		t.Fatalf("tie order %d %d", p.Rows[1].Prd, p.Rows[2].Prd)
	}
	// "abc" typed in C1POS arrives upper-cased: SETLL on ABC skips the lower-case abc
	o2, err := e.app.Sflctl(e.ctx, application.KeyEnter, "abc", o.State)
	if err != nil {
		t.Fatal(err)
	}
	if o2.List.C1pos != "ABC" {
		t.Fatalf("c1pos %q", o2.List.C1pos)
	}
	eq(t, names(e.page(o2).Rows), []string{"ABC", "ABC", "ZZZ", "1ST"})
	// the same value again is not a new position: no option rows, the list reloads from it
	o3, err := e.app.Sflctl(e.ctx, application.KeyEnter, "ABC", o2.State)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, names(e.page(o3).Rows), []string{"ABC", "ABC", "ZZZ", "1ST"})
	// a position past the last name
	o4, err := e.app.Sflctl(e.ctx, application.KeyEnter, "1st", o3.State)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, names(e.page(o4).Rows), []string{"1ST"})
	o5, err := e.app.Sflctl(e.ctx, application.KeyEnter, "2", o4.State) // digits sort after letters, and 1ST is below 2
	if err != nil || o5.List.Message != "No products found" || o5.List.Ind31 {
		t.Fatalf("%+v %v", o5.List, err)
	}
}

func TestExitKeysEndTheProgram(t *testing.T) {
	e := newEnv(t)
	o := e.start()
	for _, k := range []application.Key{application.KeyCF03, application.KeyCF12} {
		r, err := e.app.Sflctl(e.ctx, k, "", o.State)
		if err != nil || r.Next != "return" || r.State != "" {
			t.Fatalf("%v %+v %v", k, r, err)
		}
	}
	r, err := e.app.Fmt01(e.ctx, application.KeyCF03, o.State)
	if err != nil || r.Next != "return" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestFmt01KeyIsTheListRead(t *testing.T) {
	e := newEnv(t)
	e.product(1, "Solo", 0, 7, "1.00", 1)
	o, err := e.app.Fmt01(e.ctx, application.KeyEnter, "")
	if err != nil || o.Next != "SFLCTL" {
		t.Fatalf("%+v %v", o, err)
	}
	r, err := e.app.Fmt01(e.ctx, application.KeyEnter, o.State)
	if err != nil || r.Next != "SFLCTL" || !r.List.Ind31 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestRequestErrors(t *testing.T) {
	e := newEnv(t)
	e.base()
	e.product(1, "Chai", 7, 7, "1.00", 1)
	o := e.start()
	if _, err := e.app.Sflctl(e.ctx, application.KeyEnter, "", "bm90LXNlYWxlZA"); !kind(err, domainerr.InvalidArgument) {
		t.Fatalf("tampered state: %v", err)
	}
	if _, err := e.app.Sflctl(e.ctx, application.KeyEnter, "123456789012345678901", o.State); !kind(err, domainerr.InvalidArgument) {
		t.Fatalf("long c1pos: %v", err)
	}
	if _, err := e.app.Sflrec(e.ctx, application.SflrecIn{PageToken: "garbage", State: o.State}); !kind(err, domainerr.InvalidArgument) {
		t.Fatalf("page token: %v", err)
	}
	if _, err := e.choose(o, application.RowIn{Prd: 100000, Opt: "2"}); !kind(err, domainerr.InvalidArgument) {
		t.Fatalf("prod# range: %v", err)
	}
	if _, err := e.choose(o, application.RowIn{Prd: 1, Opt: "22"}); !kind(err, domainerr.InvalidArgument) {
		t.Fatalf("long option: %v", err)
	}
	d := e.mustChoose(o, application.RowIn{Prd: 1, Opt: "2"})
	if _, err := e.app.Sflctl(e.ctx, application.KeyEnter, "", d.State); !kind(err, domainerr.FailedPrecondition) {
		t.Fatalf("wrong screen: %v", err)
	}
	if _, err := e.app.Dltrec(e.ctx, application.KeyEnter, "Y", d.State); !kind(err, domainerr.FailedPrecondition) {
		t.Fatalf("wrong screen: %v", err)
	}
	if _, err := e.app.Dtlrec(e.ctx, application.DetailIn{Key: application.KeyRollUp, State: d.State}); !kind(err, domainerr.InvalidArgument) {
		t.Fatalf("key not on the format: %v", err)
	}
	if _, err := e.app.Dtlrec(e.ctx, application.DetailIn{State: o.State}); !kind(err, domainerr.FailedPrecondition) {
		t.Fatalf("detail on list state: %v", err)
	}
}

func TestValuesRefusalOfSubfileOption(t *testing.T) {
	e := newEnv(t)
	e.product(1, "Chai", 0, 7, "1.00", 1)
	o := e.start()
	_, err := e.choose(o, application.RowIn{Prd: 1, Opt: "x"}) // X is not in VALUES(' ' 2 4 5)
	r, ok := asRefused(err)
	if !ok || r.Refusal.Field != "s1opt" || r.Sealed == "" {
		t.Fatalf("%v", err)
	}
	// nothing was read or written
	if p, found := e.get(1); !found || p.Name == "" {
		t.Fatal("product changed")
	}
	// the refused row stays with the display station: Enter on the control then reads it (no option matches)
	n, err := e.app.Sflctl(e.ctx, application.KeyEnter, "", r.Sealed)
	if err != nil || n.Next != "SFLCTL" {
		t.Fatalf("%+v %v", n, err)
	}
}
