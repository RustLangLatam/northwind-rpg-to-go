package domain_test

import (
	"testing"

	"milton_prism/core/services/nw400r/domain"
)

func TestEditRules(t *testing.T) {
	ok := domain.Product{Name: "Chai", Sup: 1, Stck: 5, Onor: 0}
	cases := []struct {
		name       string
		p          domain.Product
		supMissing bool
		catMissing bool
		wantInd    int // 0 = passes
		wantMsg    string
	}{
		{"passes", ok, false, false, 0, ""},
		{"blank name", domain.Product{Name: "   "}, false, false, 51, "Product name is required"},
		{"empty name", domain.Product{}, false, false, 51, "Product name is required"},
		{"supplier missing", domain.Product{Name: "x", Sup: 9}, true, false, 52, "Supplier not found"},
		{"supplier 0 is not checked", domain.Product{Name: "x", Sup: 0}, true, false, 0, ""},
		{"category missing", ok, false, true, 53, "Category not found"},
		{"negative stock", domain.Product{Name: "x", Stck: -1}, false, false, 54, "Stock cannot be negative"},
		{"negative on order", domain.Product{Name: "x", Onor: -1}, false, false, 55, "On order cannot be negative"},
		{"first error wins: name before supplier", domain.Product{Name: "", Sup: 3}, true, true, 51, "Product name is required"},
		{"stock before on order", domain.Product{Name: "x", Stck: -1, Onor: -1}, false, false, 54, "Stock cannot be negative"},
		{"supplier before category", domain.Product{Name: "x", Sup: 3}, true, true, 52, "Supplier not found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := domain.Edit(c.p, c.supMissing, c.catMissing)
			if r.Error != (c.wantInd != 0) || r.Msg != c.wantMsg {
				t.Fatalf("got %+v", r)
			}
			for n := 51; n <= 55; n++ {
				if r.Indicator(n) != (n == c.wantInd) {
					t.Fatalf("indicator %d = %v", n, r.Indicator(n))
				}
			}
		})
	}
}

func TestCategoryCode(t *testing.T) {
	for _, c := range []struct {
		in   int64
		want string
	}{{7, "007       "}, {0, "000       "}, {999, "999       "}, {123, "123       "}} {
		got, err := domain.CategoryCode(c.in)
		if err != nil || got != c.want {
			t.Fatalf("%d: %q %v", c.in, got, err)
		}
	}
	neg, err := domain.CategoryCode(-7) // sign overpunched in the last digit, as MOVE of a negative does
	if err != nil || len(neg) != 10 || neg == "-07       " || neg[:2] != "00" {
		t.Fatalf("-7: %q %v", neg, err)
	}
	if _, err := domain.CategoryCode(1000); err != nil { // 3,0 field: high-order digit lost
		t.Fatal(err)
	}
}
