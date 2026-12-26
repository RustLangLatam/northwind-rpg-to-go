package spool_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"milton_prism/core/services/nw610r/infrastructure/spool"
)

func TestWriteStoresTheRecordsExactlyUnderAUniqueName(t *testing.T) {
	dir := t.TempDir()
	w := spool.NewFileWriter(dir)
	content := []byte("line one   \nline two   \n")
	a, err := w.Write(context.Background(), "NWINVOICE", "1001", content)
	if err != nil {
		t.Fatal(err)
	}
	b, err := w.Write(context.Background(), "NWINVOICE", "1001", content)
	if err != nil || a == b || !strings.HasPrefix(a, "NWINVOICE-1001-") || !strings.HasSuffix(a, ".prt") {
		t.Fatalf("names %q %q %v", a, b, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, a))
	if err != nil || string(got) != string(content) {
		t.Fatalf("content %q %v", got, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

func TestWriteRefusals(t *testing.T) {
	if _, err := spool.NewFileWriter("").Write(context.Background(), "NWINVOICE", "1", nil); !errors.Is(err, spool.ErrNoOutputDir) {
		t.Fatalf("no dir: %v", err)
	}
	w := spool.NewFileWriter(t.TempDir())
	for _, c := range [][2]string{{"../x", "1"}, {"NWINVOICE", "1/2"}, {"", "1"}, {"NWINVOICE", ""}} {
		if _, err := w.Write(context.Background(), c[0], c[1], nil); err == nil {
			t.Errorf("%v: want an error", c)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.Write(ctx, "NWINVOICE", "1", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	missing := spool.NewFileWriter(filepath.Join(t.TempDir(), "absent"))
	if _, err := missing.Write(context.Background(), "NWINVOICE", "1", nil); err == nil {
		t.Fatal("a missing directory must fail")
	}
}
