package workbench

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"motty/internal/studio/benchdata"
)

// These measurements belong to a dedicated process, not to normal unit tests.
// Heap is live Go objects after GC. RSS is the Windows working set of the
// entire test executable, not the sum of its Go allocations.
func workingSet(t *testing.T) uintptr {
	t.Helper()
	var counters struct {
		Size, PageFaults           uint32
		PeakWorkingSet, WorkingSet uintptr
		Other                      [6]uintptr
	}
	counters.Size = uint32(unsafe.Sizeof(counters))
	query := windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")
	if ok, _, err := query.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&counters)), uintptr(counters.Size)); ok == 0 {
		t.Fatal(err)
	}
	return counters.WorkingSet
}

func TestST028Scale(t *testing.T) {
	if os.Getenv("STUDIO_TEST_SCALE") != "1" {
		t.Skip("set STUDIO_TEST_SCALE=1 for M1 headless measurements")
	}
	start := benchNow()
	w, d := openWorkbench(t, DefaultLayout())
	requireHit(t, d, "Open Folder")
	t.Logf("welcome=%v", benchNow()-start)
	for _, kind := range []string{benchdata.Small, benchdata.Target} {
		path, f := benchmarkFile(t, kind)
		for _, phase := range []string{"first", "repeat"} {
			start = benchNow()
			benchmarkOpen(t, w, d, path)
			elapsed := benchNow() - start
			editorPoint(t, d)
			if w.doc.Text() != f.Source {
				t.Fatal("truncated", kind)
			}
			t.Logf("fixture=%s phase=%s open=%v", kind, phase, elapsed)
			w.closeDocuments(false)
		}
	}
	tabs, driver, service, root, _ := languageFixture(t)
	tabs.MonitorFiles()
	t.Cleanup(tabs.ShutdownProject)
	for round := 1; round <= 3; round++ {
		for i := range 100 {
			path := filepath.Join(root, fmt.Sprintf("source-%03d.go", i))
			if round == 1 {
				writeFile(t, path, "package demo\n")
			}
			openPointFile(t, tabs, driver, path)
		}
		callFor(t, service, tabs.openDocument, "test/ping", nil)
		if service.Status().Documents != 100 {
			t.Fatal(service.Status())
		}
		tabs.closeDocuments(true)
		pumpUntil(t, driver, func() bool { return tabs.watch.job.done == nil })
		if len(tabs.entries) != 1 || tabs.doc.Path() != "" || service.Status().Documents != 0 || len(tabs.files.conflicts) != 0 {
			t.Fatal("retained documents", service.Status())
		}
		runtime.GC()
		t.Logf("round=%d entries=%d named=0 pending_scans=%t timer=%t services=1 overlays=%d heap_B=%d working_set_B=%d", round, len(tabs.entries), tabs.watch.job.done != nil, tabs.watch.timer != nil, service.Status().Documents, heapObjects(), workingSet(t))
	}
	runtime.KeepAlive(tabs)
}

// Count only IPv4 TCP listeners owned by this test process. A job with no
// surviving descendants cannot have another child owning a listening socket.
func ownListeners(t *testing.T) int {
	t.Helper()
	query := windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
	var size uint32
	var data []byte
	for {
		var ptr uintptr
		if len(data) > 0 {
			ptr = uintptr(unsafe.Pointer(&data[0]))
		}
		status, _, _ := query.Call(ptr, uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, 3, 0)
		if status == 0 {
			break
		}
		if status != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) || size == 0 {
			t.Fatal("TCP listener query", status)
		}
		data = make([]byte, size)
	}
	n := binary.LittleEndian.Uint32(data)
	count := 0
	for i := uint32(0); i < n; i++ {
		if binary.LittleEndian.Uint32(data[4+i*24+20:]) == uint32(os.Getpid()) {
			count++
		}
	}
	return count
}

// A fresh outer job accounts for descendants of this test binary only. No
// process-name matching, global termination or kill-on-close is used.
func TestST028ProcessAccounting(t *testing.T) {
	if os.Getenv("STUDIO_TEST_PROCESSES") != "1" {
		t.Skip("run in a separate test binary with STUDIO_TEST_PROCESSES=1")
	}
	testedGopls(t)
	testedDelve(t)
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	if err = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		t.Fatal(err)
	}
	checkpoint := func(label string) {
		t.Helper()
		var info struct {
			Times                             [4]int64
			Faults, Total, Active, Terminated uint32
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			if err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil); err != nil {
				t.Fatal(err)
			}
			if info.Active <= 1 || time.Now().After(deadline) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		listeners := ownListeners(t)
		t.Logf("%s job_total=%d children=%d own_listeners=%d", label, info.Total, int(info.Active)-1, listeners)
		if info.Active != 1 || listeners != 0 {
			t.Fatal("owned processes or ports remain")
		}
	}
	checkpoint("before")
	if !t.Run("services", checkProjectTools) {
		return
	}
	checkpoint("project closed")
	for i := 1; i <= 10; i++ {
		if !t.Run(fmt.Sprintf("debug-%02d", i), TestDelveWorkspace) {
			return
		}
		checkpoint(fmt.Sprintf("debug sessions=%d", 2*i))
	}
}

func checkProjectTools(t *testing.T) {
	root := docDir(t)
	writeFile(t, filepath.Join(root, "go.mod"), "module example.invalid/st028\n\ngo 1.26.0\n")
	path := filepath.Join(root, "main.go")
	writeFile(t, path, "package main\nfunc main(){}\n")
	w, d := openTree(t, root)
	openPointFile(t, w, d, path)
	typeString(t, d, "// draft\n")
	w.changeTrust(true)
	waitFile(t, w, d)
	w.newConsole("CMD", ".")
	w.newConsole("CMD", ".")
	pumpUntil(t, d, func() bool {
		for _, c := range w.consoles.tabs {
			if c.shell == nil && !c.exited {
				return false
			}
		}
		return true
	})
	tabs := w.consoles.tabs
	if len(tabs) != 2 || !tabs[0].send([]byte("echo first-terminal\r")) {
		t.Fatal("could not open two terminals")
	}
	pumpUntil(t, d, func() bool { return strings.Contains(string(tabs[0].screen.AppendRetainedText(nil)), "first-terminal") })
	if strings.Contains(string(tabs[1].screen.AppendRetainedText(nil)), "first-terminal") {
		t.Fatal("output leaked")
	}
	paths := map[string]string{"gopls": testedGopls(t), "dlv": testedDelve(t)}
	for i := range 2 {
		if i == 1 {
			paths["go"] = filepath.Join(runtime.GOROOT(), "bin", "go.exe")
		}
		w.SetGoPaths(paths)
		w.detectTools()
		pumpUntil(t, d, func() bool { return w.discovery.ready == nil })
		service := w.language.service
		if service == nil {
			t.Fatal(w.discovery.result.Tools)
		}
		waitLanguage(t, d, "restart", func() bool { return service.Status().Phase == "Ready" }, service)
		if !w.doc.Dirty() || !strings.HasPrefix(w.doc.Text(), "// draft") || service.Status().Documents != 1 {
			t.Fatal(service.Status())
		}
		t.Logf("SDK %s: %s", w.discovery.result.Tools["go"].Source, w.discovery.result.Tools["go"].Version)
	}
	click(t, d, "Close Project")
	click(t, d, "Discard")
	waitFile(t, w, d)
	if w.folder.current != nil || w.language.service != nil || len(w.consoles.tabs) != 0 {
		t.Fatal("tools still attached")
	}
	expectFile(t, path, "package main\nfunc main(){}\n")
}
