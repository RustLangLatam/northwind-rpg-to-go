package printer

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"milton_prism/core/services/nw600r/domain"
	"milton_prism/core/services/nw600r/ports"
)

// ErrNoDirectory is returned when no printer output directory is configured.
var ErrNoDirectory = errors.New("printer: PRINT_OUTPUT_DIR is not set")

// File is the NW620R batch program: it reads the order, renders the invoice and writes the
// spooled file to the printer output directory.
//
// PORT-NOTE: [The spooled file is a file in the printer output directory] The OVRPRTF
// settings are SPLFNAME(NWINVOICE) FORMTYPE(INVOICE) HOLD(*YES) PAGESIZE(66 132): the file
// is named NWINVOICE-<order>.prt (a held file, nothing sends it to a printer), its pages
// are 66 lines of 132 characters separated by a form feed, and no record is trimmed. The
// form type travels only in this note: a file has no form type attribute.
type File struct {
	repo ports.Repository
	dir  string
}

var _ ports.InvoicePrinter = (*File)(nil)

// New builds the printer; dir is PRINT_OUTPUT_DIR.
func New(repo ports.Repository, dir string) *File { return &File{repo: repo, dir: dir} }

// Print is CALL NW620R PARM(order). A printer file that was opened and closed with no
// output line produces no spooled file: an order that is not found prints nothing.
func (p *File) Print(ctx context.Context, order domain.Dec) ([]domain.Spool, error) {
	if p.dir == "" {
		return nil, ErrNoDirectory
	}
	data, found, err := p.repo.Invoice(ctx, order)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	inv, err := domain.RenderInvoice(data)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name := domain.InvoiceSplName + "-" + data.Header.Order.Plain() + ".prt"
	tmp, err := os.CreateTemp(p.dir, ".nwinvoice-*")
	if err != nil {
		return nil, err
	}
	_, werr := tmp.WriteString(inv.Text)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(p.dir, name)); err != nil {
		_ = os.Remove(tmp.Name())
		return nil, err
	}
	return []domain.Spool{{Program: domain.InvoiceProgram, Name: domain.InvoiceSplName, Records: inv.Records}}, nil
}
