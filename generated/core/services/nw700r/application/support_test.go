package application_test

import (
	"context"
	"strings"
	"time"

	"milton_prism/core/services/nw700r/application"
	"milton_prism/core/services/nw700r/domain"
	"milton_prism/core/shared/svcruntime"
	"milton_prism/pkg/db2access"
)

type memRepo struct {
	rows []domain.Customer
	err  error
}

func (m *memRepo) ListByCountryCityCustomer(context.Context) ([]domain.Customer, error) {
	return m.rows, m.err
}

type memWriter struct {
	records []domain.Record
	calls   int
	err     error
}

func (m *memWriter) Write(_ context.Context, r []domain.Record) error {
	m.calls++
	m.records = r
	return m.err
}

// ebcdic37 collates as the host does under CCSID 37.
type ebcdic37 struct{}

func (ebcdic37) Compare(a, b string) (int, error) { return db2access.CompareText(37, a, b) }

func clockAt(y int, m time.Month, d int) svcruntime.Clock {
	return svcruntime.NewClock(time.UTC, func() time.Time { return time.Date(y, m, d, 9, 30, 0, 0, time.UTC) })
}

func newService(repo *memRepo, w *memWriter, clk svcruntime.Clock) *application.Service {
	return application.NewService(repo, ebcdic37{}, w, clk)
}

func cust(number, name, city, country string) domain.Customer {
	return domain.Customer{Number: number, Name: name, City: city, Country: country, Status: " "}
}

// at builds a 132-column line from (end column, text) pairs, written independently of
// domain.Line so the layout is checked against the O-spec end positions.
func at(parts ...any) string {
	b := []byte(strings.Repeat(" ", domain.LineWidth))
	for i := 0; i < len(parts); i += 2 {
		end, text := parts[i].(int), parts[i+1].(string)
		copy(b[end-len(text):end], text)
	}
	return string(b)
}

func texts(rs []domain.Record) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.Text
	}
	return out
}

func blank() string { return strings.Repeat(" ", domain.LineWidth) }
