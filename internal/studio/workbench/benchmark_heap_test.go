package workbench

import (
	"os"
	"runtime"
	"runtime/metrics"
	"testing"
	"time"

	"motty/internal/studio/benchdata"
)

// Run separately from latency measurements: sampling the heap can perturb
// scheduling. The sampled peak is a lower bound and is not RSS or GPU memory.
func TestST006Heap(t *testing.T) {
	if os.Getenv("STUDIO_BENCH_HEAP") != "1" {
		t.Skip("set STUDIO_BENCH_HEAP=1 for sampled document heap measurements")
	}
	for _, kind := range benchmarkInputs {
		t.Run(kind, func(t *testing.T) {
			path, fixture := benchmarkFile(t, kind)
			w, d := openWorkbench(t, DefaultLayout())
			payload, size := fixture.Source, len(fixture.Source)
			if kind == benchdata.Lines100K {
				d.SetClipboard(benchdata.Paste())
			}
			runtime.GC()
			before := heapObjects()
			peak := sampleHeap(func() {
				benchmarkOpen(t, w, d, path)
				editOnce(t, d, false)
				undoOnce(t, d)
				if kind == benchdata.Lines100K {
					editOnce(t, d, true)
					undoOnce(t, d)
				}
			})
			runtime.GC()
			retained := heapObjects()
			if w.doc.Text() != payload {
				t.Fatal("heap scenario did not restore the opened buffer")
			}
			t.Logf("bytes=%d base_heap_B=%d sampled_peak_heap_B=%d retained_heap_B=%d peak_delta_B=%d retained_delta_B=%d",
				size, before, peak, retained, int64(peak)-int64(before), int64(retained)-int64(before))
			runtime.KeepAlive(w)
			runtime.KeepAlive(d)
		})
	}
}

func heapObjects() uint64 {
	sample := [1]metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample[:])
	return sample[0].Value.Uint64()
}

func sampleHeap(run func()) (peak uint64) {
	stop := make(chan struct{})
	done := make(chan uint64, 1)
	before := heapObjects()
	go func() {
		clock := time.NewTicker(2 * time.Millisecond)
		defer clock.Stop()
		peak := before
		for {
			select {
			case <-clock.C:
				peak = max(peak, heapObjects())
			case <-stop:
				done <- max(peak, heapObjects())
				return
			}
		}
	}()
	defer func() {
		close(stop)
		peak = <-done
	}()
	run()
	return
}
