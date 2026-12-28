package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const traceFixture = `other output
viva trace: w1 open "Studio" 1080x680
viva trace: w1 frame 1 reason=open paint=42.000ms publish=0.750ms
viva trace: w1 frame 2 reason=scroll paint=32.000ms publish=1.000ms present=3.000ms input-to-present=36.000ms
viva trace: w1 frame 3 reason=scroll,timer paint=34.000ms publish=1.000ms present=2.000ms input-to-present=40.000ms
viva trace: w1 frame 4 reason=scroll paint=1.000ms publish=0.500ms empty
`

func TestSummarizeLongFramesByMetric(t *testing.T) {
	var out bytes.Buffer
	if err := summarize(strings.NewReader(traceFixture), &out, "scroll", "cpu", 33*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	const cpu = "reason=\"scroll\" metric=cpu frames=3 p50=33ms p95=35ms max=35ms budget=33ms long=1\nw1 frame 3 reason=scroll,timer cpu=35ms\n"
	if out.String() != cpu {
		t.Fatalf("unexpected CPU frame summary: %q", out.String())
	}
	out.Reset()
	if err := summarize(strings.NewReader(traceFixture), &out, "scroll", "input-to-present", 33*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "frames=2 p50=36ms p95=40ms max=40ms budget=33ms long=2") {
		t.Fatalf("unexpected native frame summary: %q", out.String())
	}
	if err := summarize(strings.NewReader(traceFixture), &out, "open", "present", 33*time.Millisecond); err == nil {
		t.Fatal("trace without presentation should not silently report success")
	}
}

func TestFixtureCommandDoesNotClobberDestination(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bench.go")
	var out bytes.Buffer
	if err := run([]string{"fixture", "-kind", "100KiB", path}, &out); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil || len(original) != 100<<10 {
		t.Fatalf("fixture size %d, err=%v", len(original), err)
	}
	if err := run([]string{"fixture", "-kind", "LongLine", path}, &out); err == nil {
		t.Fatal("fixture generator unexpectedly overwrote existing file")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
		t.Fatal("existing file was changed")
	}
}
