package workspace

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func moveExclusive(root, from, to string) error {
	a, err := windows.UTF16PtrFromString(filepath.Join(root, from))
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(filepath.Join(root, to))
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, 0)
}

// IFileOperation with FOFX_RECYCLEONDELETE. Never retry with os.Remove.
func recycle(path string) error {
	// A remote share or removable device may silently degrade a shell
	// delete to a permanent one. Do not even queue a delete there.
	volume, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + `\`)
	if err != nil || windows.GetDriveType(volume) != windows.DRIVE_FIXED {
		return errors.New("Recycle Bin unavailable on this drive")
	}
	var bin struct {
		Size         uint32
		Bytes, Items int64
	}
	bin.Size = uint32(unsafe.Sizeof(bin))
	hr, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("SHQueryRecycleBinW").Call(uintptr(unsafe.Pointer(volume)), uintptr(unsafe.Pointer(&bin)))
	if err = hresult(hr); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		return err
	}
	defer windows.CoUninitialize()
	cls := windows.GUID{Data1: 0x3ad05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xb8, 0x5b, 0xdb, 0x8e, 0x09}}
	iid, _ := windows.GUIDFromString("{947AAB5F-0A5C-4C13-B4D6-4BF7836FC9F8}")
	itemID, _ := windows.GUIDFromString("{43826D1E-E718-42EE-BC55-A1E261C37BFE}")
	var op, item *shellObject
	hr, _, _ = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&op)))
	if err := hresult(hr); err != nil {
		return err
	}
	defer op.invoke(2, 0, 0)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	hr, _, _ = windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName").Call(uintptr(unsafe.Pointer(name)), 0, uintptr(unsafe.Pointer(&itemID)), uintptr(unsafe.Pointer(&item)))
	if err = hresult(hr); err != nil {
		return err
	}
	defer item.invoke(2, 0, 0)
	if err = op.invoke(5, 0x80000|0x40|0x4000, 0); err != nil {
		return err
	}
	if err = op.invoke(18, uintptr(unsafe.Pointer(item)), 0); err != nil {
		return err
	}
	if err = op.invoke(21, 0, 0); err != nil {
		return err
	}
	var aborted int32
	if err = op.invoke(22, uintptr(unsafe.Pointer(&aborted)), 0); err != nil {
		return err
	}
	if aborted != 0 {
		return errors.New("recycling cancelled")
	}
	return nil
}

type shellObject struct{ vt *[23]uintptr }

func hresult(hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("Recycle Bin unavailable: %#x", uint32(hr))
	}
	return nil
}

func (o *shellObject) invoke(i int, a, b uintptr) error {
	hr, _, _ := syscall.SyscallN(o.vt[i], uintptr(unsafe.Pointer(o)), a, b)
	return hresult(hr)
}
