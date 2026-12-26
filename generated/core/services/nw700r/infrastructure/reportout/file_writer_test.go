package reportout_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"milton_prism/core/services/nw700r/domain"
	"milton_prism/core/services/nw700r/infrastructure/reportout"
	"milton_prism/core/shared/domainerr"
	"milton_prism/core/shared/svcruntime"
)

func fixedClock() svcruntime.Clock {
	return svcruntime.NewClock(time.UTC, func() time.Time { return time.Date(2026, time.December, 25, 9, 30, 0, 0, time.UTC) })
}

func TestWriteKeepsEveryRecordExactAndMarksPages(t *testing.T) {
	dir := t.TempDir()
	w, err := reportout.NewFileWriter(dir, fixedClock(), false)
	if err != nil {
		t.Fatal(err)
	}
	a := "A" + strings.Repeat(" ", 131)
	b := "B" + strings.Repeat(" ", 131)
	if err := w.Write(context.Background(), []domain.Record{{Text: a}, {Text: b, NewPage: true}}); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) != 1 || !strings.HasSuffix(files[0], ".txt") {
		t.Fatalf("files %v (a temporary file was left behind or the name is wrong)", files)
	}
	got, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != a+"\n\f"+b+"\n" {
		t.Fatalf("content %q", got)
	}
}

func TestWriteRefusesAnUnwritableDirectory(t *testing.T) {
	w, _ := reportout.NewFileWriter(filepath.Join(t.TempDir(), "missing"), fixedClock(), false)
	err := w.Write(context.Background(), []domain.Record{{Text: "x"}})
	if k, _ := domainerr.KindOf(err); k != domainerr.Unavailable {
		t.Fatalf("err %v", err)
	}
}

func TestWriteChecksContextBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	w, _ := reportout.NewFileWriter(dir, fixedClock(), true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := w.Write(ctx, []domain.Record{{Text: "x"}}); err == nil {
		t.Fatal("a canceled context was written")
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 0 {
		t.Fatalf("files %v", files)
	}
}

func TestNewFileWriterNeedsADirectory(t *testing.T) {
	if _, err := reportout.NewFileWriter("", fixedClock(), false); err == nil {
		t.Fatal("empty directory accepted")
	}
}

func TestWriteWithLogSwitchStillWrites(t *testing.T) {
	dir := t.TempDir()
	w, _ := reportout.NewFileWriter(dir, fixedClock(), true)
	if err := w.Write(context.Background(), []domain.Record{{Text: "x"}}); err != nil {
		t.Fatal(err)
	}
}
