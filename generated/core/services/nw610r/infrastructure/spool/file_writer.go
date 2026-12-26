// Package spool is the printer: it stores a spooled file in the output directory.
package spool

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"milton_prism/core/services/nw610r/ports"
)

// ErrNoOutputDir is returned when PRINT_OUTPUT_DIR names no directory: nothing is printed.
var ErrNoOutputDir = errors.New("spool: no output directory is configured (PRINT_OUTPUT_DIR)")

// FileWriter writes each spooled file to Dir.
type FileWriter struct{ dir string }

var _ ports.SpoolWriter = (*FileWriter)(nil)

// NewFileWriter returns a writer for dir ("" prints nothing).
func NewFileWriter(dir string) *FileWriter { return &FileWriter{dir: dir} }

func safeName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// Write stores content as <splfname>-<order>-<unique>.prt. The file is written to a
// temporary file of the target directory and renamed into place; ctx is checked first.
func (w *FileWriter) Write(ctx context.Context, splfname, order string, content []byte) (string, error) {
	if w.dir == "" {
		return "", ErrNoOutputDir
	}
	if !safeName(splfname) || !safeName(order) {
		return "", errors.New("spool: the spooled file name has characters outside A-Z, 0-9 and _")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(w.dir, fmt.Sprintf("%s-%s-*.tmp", splfname, order))
	if err != nil {
		return "", fmt.Errorf("spool: create: %w", err)
	}
	name := tmp.Name()
	cleanup := func() { _ = os.Remove(name) }
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		cleanup()
		return "", fmt.Errorf("spool: write: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return "", fmt.Errorf("spool: close: %w", err)
	}
	final := strings.TrimSuffix(name, ".tmp") + ".prt"
	if err := os.Rename(name, final); err != nil {
		cleanup()
		return "", fmt.Errorf("spool: rename: %w", err)
	}
	return filepath.Base(final), nil
}
