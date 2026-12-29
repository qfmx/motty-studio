package delve

import (
	"context"
	"debug/buildinfo"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (c Config) process(pid uint32) (Process, error) {
	invalid := errors.New("not a local Go process owned by this user")
	if pid == 0 || pid == uint32(os.Getpid()) {
		return Process{}, invalid
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ|windows.PROCESS_VM_WRITE|windows.PROCESS_VM_OPERATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return Process{}, err
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return Process{}, err
	}
	defer token.Close()
	owner, err := token.GetTokenUser()
	if err != nil {
		return Process{}, err
	}
	self, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || !self.User.Sid.Equals(owner.User.Sid) {
		return Process{}, invalid
	}
	var start, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &start, &exit, &kernel, &user); err != nil {
		return Process{}, err
	}
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return Process{}, err
	}
	path := windows.UTF16ToString(buf[:n])
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) || strings.EqualFold(filepath.Clean(path), filepath.Clean(c.Command)) {
		return Process{}, invalid
	}
	if _, err := buildinfo.ReadFile(path); err != nil {
		return Process{}, invalid
	}
	if status, err := windows.WaitForSingleObject(h, 0); err != nil || status != uint32(windows.WAIT_TIMEOUT) {
		return Process{}, invalid
	}
	return Process{PID: pid, Path: path, Started: time.Unix(0, start.Nanoseconds()).UTC()}, nil
}

// Processes runs on a worker. A manual PID uses the same inspection as the
// picker; uninspectable processes are never offered for confirmation.
func (c Config) Processes(ctx context.Context, pid uint32) ([]Process, error) {
	if pid != 0 {
		p, err := c.process(pid)
		if err != nil {
			return nil, err
		}
		return []Process{p}, nil
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snapshot)
	var rows []Process
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if p, err := c.process(entry.ProcessID); err == nil {
			rows = append(rows, p)
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, err
	}
	return rows, nil
}
