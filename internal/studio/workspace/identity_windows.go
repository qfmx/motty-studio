package workspace

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func (r Root) StorageID() string {
	f, err := os.Open(r.path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(r.info, info) {
		return ""
	}
	var i windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &i) != nil {
		return ""
	}
	return fmt.Sprintf("%x-%x-%x-%x", i.VolumeSerialNumber, i.FileIndexHigh, i.FileIndexLow, i.CreationTime.Nanoseconds())
}

func ProcessAlive(pid int) bool {
	p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return err != windows.ERROR_INVALID_PARAMETER
	}
	defer windows.CloseHandle(p)
	status, _ := windows.WaitForSingleObject(p, 0)
	return status != windows.WAIT_OBJECT_0
}
