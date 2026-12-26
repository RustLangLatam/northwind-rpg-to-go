// Package output writes the printed invoice as a file in the spool directory.
package output

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	applog "milton_prism/pkg/log"
)

// FilePrinter writes each invoice to <Dir>/NWINVOICE_<order>.txt (the spooled file name the
// CL NW620C gives with SPLFNAME(NWINVOICE)): a temporary file in Dir, renamed into place.
type FilePrinter struct {
	Dir string
	// LogLines logs each printed record at Debug (NW620R_LOG_OUTPUT=true), quoted.
	LogLines bool
}

// Write stores the document.
func (p FilePrinter) Write(ctx context.Context, order cobolnum.Dec, document []byte) error {
	if p.Dir == "" {
		return errors.New("output: the spool directory is not configured")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(p.Dir, 0o750); err != nil {
		return fmt.Errorf("output: create spool directory: %w", err)
	}
	tmp, err := os.CreateTemp(p.Dir, ".nwinvoice-*")
	if err != nil {
		return fmt.Errorf("output: create temporary file: %w", err)
	}
	name := tmp.Name()
	if _, err := tmp.Write(document); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return fmt.Errorf("output: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("output: close: %w", err)
	}
	final := filepath.Join(p.Dir, "NWINVOICE_"+order.Plain()+".txt")
	if err := os.Rename(name, final); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("output: rename into place: %w", err)
	}
	if p.LogLines {
		for _, rec := range strings.Split(strings.TrimSuffix(string(document), "\n"), "\n") {
			applog.Debugf("nw620r: printed record=%s", strconv.Quote(rec))
		}
	}
	return nil
}
