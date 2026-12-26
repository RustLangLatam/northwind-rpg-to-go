// Package reportout delivers the printed report: a file in the output directory and, on
// an explicit switch, the debug log.
package reportout

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"milton_prism/core/services/nw700r/domain"
	"milton_prism/core/services/nw700r/ports"
	applog "milton_prism/pkg/log"
)

var _ ports.ReportWriter = (*FileWriter)(nil)

// Clock is the business clock that names the file.
type Clock interface{ Now() time.Time }

// FileWriter writes each report to its own file in Dir. A line is its 132 characters,
// trailing blanks included, then a newline; the first line of a new page is preceded by
// a form feed.
type FileWriter struct {
	dir   string
	clock Clock
	log   bool
}

// NewFileWriter returns a writer into dir. logLines (NW700R_REPORT_LOG) also logs every
// print line at debug level, quoted.
func NewFileWriter(dir string, clock Clock, logLines bool) (*FileWriter, error) {
	if dir == "" {
		return nil, errors.New("the report output directory is empty")
	}
	return &FileWriter{dir: dir, clock: clock, log: logLines}, nil
}

// Write stores the report: a temporary file in the target directory, renamed into place.
func (w *FileWriter) Write(ctx context.Context, records []domain.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(w.dir, ".nw700r-*.tmp")
	if err != nil {
		return domain.ErrReportNotWritten(err)
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()
	bw := bufio.NewWriter(tmp)
	for _, r := range records {
		if r.NewPage {
			if err := bw.WriteByte('\f'); err != nil {
				_ = tmp.Close()
				return domain.ErrReportNotWritten(err)
			}
		}
		if _, err := bw.WriteString(r.Text + "\n"); err != nil {
			_ = tmp.Close()
			return domain.ErrReportNotWritten(err)
		}
		if w.log {
			applog.Debugf("nw700r report line: %s", strconv.Quote(r.Text))
		}
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return domain.ErrReportNotWritten(err)
	}
	if err := tmp.Close(); err != nil {
		return domain.ErrReportNotWritten(err)
	}
	name := filepath.Join(w.dir, fmt.Sprintf("NW700R_%s.txt", w.clock.Now().Format("20060102T150405.000000000")))
	if err := os.Rename(tmpName, name); err != nil {
		return domain.ErrReportNotWritten(err)
	}
	renamed = true
	return nil
}
