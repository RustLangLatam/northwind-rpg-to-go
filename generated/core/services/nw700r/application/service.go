// Package application runs the NW700R customer list: it reads the primary file in key
// order, drives the RPG cycle and hands the printed report to the output port.
package application

import (
	"context"

	"milton_prism/core/services/nw700r/ports"
)

// Summary is what one run printed.
type Summary struct {
	Customers int // records read from CUSMSTL2
	Lines     int // print lines in the report
}

// Service is the NW700R program.
type Service struct {
	customers ports.CustomerRepository
	collator  ports.TextCollator
	out       ports.ReportWriter
	clock     ports.Clock
}

// NewService wires the ports.
func NewService(customers ports.CustomerRepository, collator ports.TextCollator, out ports.ReportWriter, clock ports.Clock) *Service {
	return &Service{customers: customers, collator: collator, out: out, clock: clock}
}

// Run is NW700R (submitted by NW700C): print the customer list by country.
//
// PORT-NOTE: [A report with no customer still prints headings and the total lines] The program always prints the 1P headings on its first cycle, so a printer file with no output line never happens and no empty-spool case exists; with no customer the L1 and LR total lines print with blank counts (measured per the cycle contract, not replayed).
func (s *Service) Run(ctx context.Context) (Summary, error) {
	customers, err := s.customers.ListByCountryCityCustomer(ctx)
	if err != nil {
		return Summary{}, err
	}
	prog, err := newProgram(s.clock.Now(), s.collator)
	if err != nil {
		return Summary{}, err
	}
	if err := prog.run(ctx, customers); err != nil {
		return Summary{}, err
	}
	records := prog.printer.Records()
	if err := s.out.Write(ctx, records); err != nil {
		return Summary{}, err
	}
	return Summary{Customers: len(customers), Lines: len(records)}, nil
}
