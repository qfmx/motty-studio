package workbench

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows' time.Now may advance only at the system timer's tick rate. The
// benchmark's per-operation samples need QPC, just like testing.B on Windows.
var benchNow = func() func() time.Duration {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	counter := kernel.NewProc("QueryPerformanceCounter")
	frequency := kernel.NewProc("QueryPerformanceFrequency")
	var hz, base int64
	if ok, _, _ := frequency.Call(uintptr(unsafe.Pointer(&hz))); ok == 0 || hz <= 0 {
		start := time.Now()
		return func() time.Duration { return time.Since(start) }
	}
	counter.Call(uintptr(unsafe.Pointer(&base)))
	return func() time.Duration {
		var point int64
		counter.Call(uintptr(unsafe.Pointer(&point)))
		return time.Duration(float64(point-base) * float64(time.Second) / float64(hz))
	}
}()
