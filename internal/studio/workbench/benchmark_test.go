package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/studio/benchdata"
)

var benchmarkInputs = []string{benchdata.Small, benchdata.Lines100K, benchdata.LongLine, benchdata.Target}

func benchmarkFile(t testing.TB, kind string) (string, benchdata.Fixture) {
	t.Helper()
	fixture, err := benchdata.Make(kind)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), kind+".go")
	if err := os.WriteFile(path, []byte(fixture.Source), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, fixture
}

func benchmarkOpen(t testing.TB, w *Workbench, d *app.Driver, path string) {
	t.Helper()
	w.OpenPath(path)
	waitFile(t, w, d)
	if !strings.HasPrefix(w.files.status, "Opened ") {
		t.Fatal(w.files.status)
	}
}

func TestST014LargeDocument(t *testing.T) {
	path, fixture := benchmarkFile(t, benchdata.Target)
	if fixture.Lines != 100_000 || len(fixture.Source) != 10<<20 {
		t.Fatalf("unexpected target fixture: %d lines, %d bytes", fixture.Lines, len(fixture.Source))
	}
	w, d := openWorkbench(t, DefaultLayout())
	benchmarkOpen(t, w, d, path)
	if !w.doc.Large() || w.doc.CanCheckGoSyntax() || w.doc.Text() != fixture.Source {
		t.Fatal("expected the complete 10 MiB document with syntax analysis paused")
	}
	editorPoint(t, d)
	if err := d.Type("// 中文🙂e\u0301\n"); err != nil {
		t.Fatal(err)
	}
	want := "// 中文🙂e\u0301\n" + fixture.Source
	shortcut(t, d, 's')
	waitFile(t, w, d)
	if w.doc.Dirty() {
		t.Fatal(w.files.status)
	}
	w.closeDocuments(false)
	benchmarkOpen(t, w, d, path)
	if w.doc.Text() != want {
		t.Fatal("large document changed during save and reopen")
	}
}

func BenchmarkST006Open(b *testing.B) {
	for _, kind := range benchmarkInputs {
		b.Run(kind, func(b *testing.B) {
			path, f := benchmarkFile(b, kind)
			w, driver := openWorkbench(b, DefaultLayout())
			// Warm the OS file cache but keep the timed first viewport of each
			// newly opened buffer. The existing workbench is not recreated.
			benchmarkOpen(b, w, driver, path)
			b.ReportAllocs()
			b.SetBytes(int64(len(f.Source)))
			samples := make(timings, 0, 1024)
			for b.Loop() {
				w.closeDocuments(false)
				start := benchNow()
				benchmarkOpen(b, w, driver, path)
				samples = append(samples, benchNow()-start)
			}
			if w.doc.Text() != f.Source {
				b.Fatal("first viewport did not open the requested file")
			}
			editorPoint(b, driver) // confirms a painted and placed editor
			samples.report(b, "open")
		})
	}
}

func BenchmarkST006Interaction(b *testing.B) {
	for _, kind := range benchmarkInputs {
		b.Run(kind, func(b *testing.B) {
			path, f := benchmarkFile(b, kind)
			b.Run("Scroll", func(b *testing.B) {
				w, d := openWorkbench(b, DefaultLayout())
				benchmarkOpen(b, w, d, path)
				point, initial := editorPoint(b, d)
				event := gfx.ScrollEvent{X: point.X, Y: point.Y, Precise: true}
				if kind == benchdata.LongLine {
					event.DeltaX = 64
				} else {
					event.DeltaY = 64
				}
				if err := d.Scroll(event); err != nil {
					b.Fatal(err)
				}
				if _, offset := editorPoint(b, d); offset == initial {
					b.Fatal("scroll did not move the rendered source")
				}
				b.ReportAllocs()
				samples := make(timings, 0, 1024)
				steps := 0
				for b.Loop() {
					// Traverse new rows in consecutive events. Reverse well before
					// the edge when an adaptive run needs more than 128 iterations.
					if steps == 128 {
						event.DeltaX, event.DeltaY = -event.DeltaX, -event.DeltaY
						steps = 0
					}
					steps++
					start := benchNow()
					if err := d.Scroll(event); err != nil {
						b.Fatal(err)
					}
					samples = append(samples, benchNow()-start)
				}
				samples.report(b, "scroll")
			})
			b.Run("InputUndo", func(b *testing.B) { benchmarkEdits(b, path, f, false) })
			if kind == benchdata.Lines100K {
				b.Run("PasteUndo", func(b *testing.B) { benchmarkEdits(b, path, f, true) })
			}
		})
	}
}

func editorPoint(t testing.TB, d *app.Driver) (gfx.Point, int) {
	t.Helper()
	frame := d.Snapshot()
	for i, h := range frame.Hits {
		if h.Role != gfx.RoleTextField || h.Label != "Go source" {
			continue
		}
		geometry, ok := frame.HitTextAt(i)
		if !ok || geometry.Placement == nil {
			continue
		}
		x, y := center(geometry.Bounds)
		point := gfx.Point{X: x, Y: y}
		if offset, ok := geometry.Placement.OffsetAt(point); ok {
			return point, offset
		}
	}
	t.Fatal("code editor did not produce a placed text viewport")
	return gfx.Point{}, 0
}

func editOnce(t testing.TB, d *app.Driver, paste bool) {
	t.Helper()
	if paste {
		if handled, err := d.ShortcutChord(ui.Primary, 'v'); err != nil || !handled {
			t.Fatalf("paste: handled=%t, %v", handled, err)
		}
	} else if err := d.Type("中"); err != nil {
		t.Fatal(err)
	}
}

func undoOnce(t testing.TB, d *app.Driver) {
	t.Helper()
	if handled, err := d.ShortcutChord(ui.Primary, 'z'); err != nil || !handled {
		t.Fatalf("undo: handled=%t, %v", handled, err)
	}
}

func benchmarkEdits(b *testing.B, path string, f benchdata.Fixture, paste bool) {
	w, d := openWorkbench(b, DefaultLayout())
	benchmarkOpen(b, w, d, path)
	insert := "中"
	if paste {
		insert = benchdata.Paste()
		d.SetClipboard(insert)
	}
	editOnce(b, d, paste)
	if got := w.doc.Text(); !strings.HasPrefix(got, insert) || len(got) != len(f.Source)+len(insert) {
		b.Fatal("edit did not insert its payload")
	}
	undoOnce(b, d)
	if w.doc.Text() != f.Source {
		b.Fatal("undo did not restore source")
	}
	b.ReportAllocs()
	edits, undos := make(timings, 0, 1024), make(timings, 0, 1024)
	for b.Loop() {
		start := benchNow()
		editOnce(b, d, paste)
		edited := benchNow()
		undoOnce(b, d)
		finished := benchNow()
		edits = append(edits, edited-start)
		undos = append(undos, finished-edited)
	}
	if w.doc.Text() != f.Source || w.doc.Dirty() {
		b.Fatal("benchmark did not return to the saved state")
	}
	edits.report(b, "edit")
	undos.report(b, "undo")
}

type timings []time.Duration

func (s timings) report(b *testing.B, phase string) {
	slices.Sort(s)
	n := len(s)
	if n == 0 {
		return
	}
	percentile := func(p int) float64 { return float64(s[(p*n+99)/100-1]) / float64(time.Millisecond) }
	firstSlow := 0
	for firstSlow < n && s[firstSlow] <= 33*time.Millisecond {
		firstSlow++
	}
	b.ReportMetric(percentile(50), phase+"-p50-ms")
	b.ReportMetric(percentile(95), phase+"-p95-ms")
	b.ReportMetric(percentile(100), phase+"-max-ms")
	b.ReportMetric(float64(n-firstSlow), phase+"-over33-count")
}
