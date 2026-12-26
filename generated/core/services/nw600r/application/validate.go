package application

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"milton_prism/core/services/nw600r/domain"
	"milton_prism/core/shared/domainerr"
)

// spec is a screen field's size: characters for a character field, or digits and
// decimals for a numeric one.
type spec struct {
	name          string
	chars         int
	digits, scale int
}

var headerSpecs = []spec{
	{name: "h1cust", chars: 5}, {name: "h1emp", digits: 5}, {name: "h1odat", digits: 6},
	{name: "h1rdat", digits: 6}, {name: "h1shpv", chars: 1}, {name: "h1frt", digits: 7, scale: 2},
	{name: "h1snam", chars: 40}, {name: "h1sadr", chars: 60}, {name: "h1scty", chars: 15},
	{name: "h1sreg", chars: 15}, {name: "h1spst", chars: 10}, {name: "h1scnt", chars: 15},
}

func lineSpecs() []spec {
	out := []spec{{name: "l0prt", chars: 1}}
	for i := 0; i < 10; i++ {
		n := lineSuffix(i)
		out = append(out, spec{name: "lprd" + n, digits: 5}, spec{name: "lqty" + n, digits: 5},
			spec{name: "lprc" + n, digits: 7, scale: 2}, spec{name: "ldsc" + n, digits: 2})
	}
	return out
}

// checkFields refuses a value longer than its field or outside its PIC, naming the field
// and the range; nothing is truncated silently.
func checkFields(specs []spec, sent map[string]string) error {
	for _, sp := range specs {
		v, ok := sent[sp.name]
		if !ok {
			continue
		}
		if sp.digits == 0 {
			if utf8.RuneCountInString(v) > sp.chars {
				return domain.FieldRange(strings.ToUpper(sp.name) + " holds at most " + strconv.Itoa(sp.chars) + " characters")
			}
			continue
		}
		if err := checkNumber(strings.ToUpper(sp.name), v, sp.digits, sp.scale, false); err != nil {
			return err
		}
	}
	return nil
}

// checkNumber accepts plain decimal text that fits digits (of which scale are decimals).
func checkNumber(name, v string, digits, scale int, signed bool) error {
	t := v
	neg := strings.HasPrefix(t, "-")
	if neg {
		t = t[1:]
	}
	ip, fp, _ := strings.Cut(t, ".")
	ok := ip != "" && (!neg || signed)
	for _, r := range ip + fp {
		ok = ok && r >= '0' && r <= '9'
	}
	ip = strings.TrimLeft(ip, "0")
	if !ok || len(ip) > digits-scale || len(fp) > scale {
		max := strings.Repeat("9", digits-scale)
		if scale > 0 {
			max += "." + strings.Repeat("9", scale)
		}
		low := "0"
		if signed {
			low = "-" + max
		}
		return domain.FieldRange(name + " must be " + low + " to " + max)
	}
	return nil
}

// fitIn moves a screen value into a character field of length n.
func fitIn(c *domain.Calc, n int, s string) string {
	out, err := domain.Fit(n, s)
	if err != nil && c.Err == nil {
		c.Err = err
	}
	return out
}

// argErr keeps a classified error and makes anything else Internal.
func argErr(err error) error {
	if kind, _ := domainerr.KindOf(err); kind != domainerr.Internal {
		return err
	}
	return domain.Internal(err)
}
