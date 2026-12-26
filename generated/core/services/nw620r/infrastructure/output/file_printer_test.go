package output_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	cobolnum "github.com/RustLangLatam/cobolnum-go"

	"milton_prism/core/services/nw620r/infrastructure/output"
	"milton_prism/pkg/rpgops"
)

func order(t *testing.T, s string) cobolnum.Dec {
	p, err := rpgops.NewPic(7, 0)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := p.ParseDec(s, cobolnum.Truncation)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestWriteRenamesIntoPlace(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "spool")
	p := output.FilePrinter{Dir: dir, LogLines: true}
	doc := []byte("LINE ONE   \nLINE TWO   \n")
	if err := p.Write(context.Background(), order(t, "1001"), doc); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries %v %v", entries, err)
	}
	if !strings.HasPrefix(entries[0].Name(), "NWINVOICE_") || strings.HasPrefix(entries[0].Name(), ".") {
		t.Fatalf("file %s", entries[0].Name())
	}
	got, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil || string(got) != string(doc) {
		t.Fatalf("content %q %v", got, err)
	}
	// a second print of the same order replaces the file
	if err := p.Write(context.Background(), order(t, "1001"), []byte("NEW\n")); err != nil {
		t.Fatal(err)
	}
	if entries, _ = os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("entries after rewrite %d", len(entries))
	}
}

func TestWriteErrors(t *testing.T) {
	if err := (output.FilePrinter{}).Write(context.Background(), order(t, "1"), []byte("x")); err == nil {
		t.Fatal("no directory configured must fail")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := t.TempDir()
	if err := (output.FilePrinter{Dir: dir}).Write(ctx, order(t, "1"), []byte("x")); err == nil {
		t.Fatal("a canceled context must not write")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal("nothing may be written after cancel")
	}
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (output.FilePrinter{Dir: blocker}).Write(context.Background(), order(t, "1"), []byte("x")); err == nil {
		t.Fatal("a directory that is a file must fail")
	}
}
